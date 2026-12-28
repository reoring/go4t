package nativesynth

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/extract"
	"github.com/reoring/go4t/internal/native"
	"github.com/reoring/go4t/internal/nativebind"
	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify"
)

type Request struct {
	Input, Against, Function string
	Source, Domain           []byte
	Limit                    uint64
}

type StageReport struct {
	Alias     string         `json:"alias"`
	Target    string         `json:"target"`
	Axes      []string       `json:"axes"`
	Expected  uint64         `json:"expected"`
	Synthesis string         `json:"synthesis"`
	Core      *verify.Report `json:"core,omitempty"`
	Uncovered *uint64        `json:"uncovered,omitempty"`
}

// Report separates proving the authored equations, validating the lowering,
// and comparing raw Go inputs. The outer verdict refers to the weakest gate.
type Report struct {
	Function  string              `json:"function"`
	Verdict   verify.Verdict      `json:"verdict"`
	Phase     string              `json:"phase"`
	Reason    string              `json:"reason,omitempty"`
	Synthesis string              `json:"synthesis,omitempty"`
	Build     map[string]string   `json:"build,omitempty"`
	Reference string              `json:"reference_sha256,omitempty"`
	Unused    []string            `json:"unused,omitempty"`
	Domain    *native.Domain      `json:"domain,omitempty"`
	Stages    []StageReport       `json:"stages,omitempty"`
	Raw       *native.RawEvidence `json:"raw,omitempty"`
	Digests   map[string]string   `json:"sha256,omitempty"`
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

// Run leaves all files private until both comparisons have finished. The CLI
// checks the reference again immediately before publishing the review bundle.
func Run(ctx context.Context, req Request) (Report, map[string][]byte, *native.Reference) {
	r := Report{Function: req.Function, Phase: "synthesis", Verdict: verify.Unknown}
	fail := func(v verify.Verdict, err error) (Report, map[string][]byte, *native.Reference) {
		r.Verdict, r.Reason = v, err.Error()
		if ctx.Err() != nil {
			r.Verdict, r.Reason = verify.Bounded, ctx.Err().Error()
		}
		return r, nil, nil
	}
	p, err := assemble(req.Input, req.Source)
	if err != nil {
		v := verify.Unknown
		for _, kind := range []string{"CONFLICT", "UNDERSPECIFIED", "UNSUPPORTED", "UNKNOWN"} {
			if strings.Contains(err.Error(), kind+":") {
				r.Synthesis = kind
				break
			}
		}
		if r.Synthesis == "UNSUPPORTED" {
			v = verify.Unsupported
		}
		return fail(v, err)
	}
	r.Synthesis = "SYNTHESIZED"
	files := make(map[string][]byte, len(p.Stages)+1)
	for i, s := range p.Stages {
		files[fmt.Sprintf("stage%d.gt", i)] = s.Source
		r.Stages = append(r.Stages, StageReport{Alias: s.Alias, Target: s.Target, Axes: s.Axes, Expected: 1 << len(s.Axes), Synthesis: r.Synthesis})
	}
	r.Phase = "reference"
	var session extract.Session
	ref, err := session.NativeReference(req.Against, req.Function)
	if err != nil {
		return fail(verify.Unsupported, err)
	}
	p.Ref = ref
	r.Build, r.Reference = ref.Build, ref.Digest
	r.Phase = "binding"
	if err := nativebind.Bind(p); err != nil {
		return fail(verify.Unsupported, err)
	}
	r.Unused = p.Unused
	r.Phase = "domain"
	domain, err := nativebind.Domain(p, req.Domain, req.Limit)
	if errors.Is(err, nativebind.ErrLimit) {
		return fail(verify.Bounded, err)
	}
	if err != nil {
		return fail(verify.Unsupported, err)
	}
	r.Domain = &domain
	r.Phase = "emission"
	candidate, err := codegen.GenerateNative(p)
	if err != nil {
		return fail(verify.Unknown, err)
	}
	files["candidate.go"] = candidate.Source
	r.Digests = make(map[string]string, len(files))
	for name, data := range files {
		r.Digests[name] = digest(data)
	}
	r.Phase = "core"
	for i, stage := range p.Stages {
		if ctx.Err() != nil {
			return fail(verify.Bounded, ctx.Err())
		}
		core, err := verification.CompareCore(ctx, stage, candidate, i)
		if err != nil {
			return fail(verify.Unknown, fmt.Errorf("stage %s: %w", stage.Alias, err))
		}
		sr := &r.Stages[i]
		sr.Core = &core
		if err := complete(core, sr.Expected); err != nil {
			return fail(failureVerdict(core), fmt.Errorf("stage %s: %w", stage.Alias, err))
		}
	}
	r.Phase = "raw"
	if ctx.Err() != nil {
		return fail(verify.Bounded, ctx.Err())
	}
	if err := extract.RecheckNative(ref); err != nil {
		return fail(verify.Unknown, err)
	}
	raw, err := verification.CompareRaw(ctx, p, domain, candidate)
	if err != nil {
		return fail(verify.Unknown, err)
	}
	r.Raw = &raw
	if err := complete(raw.Report, domain.Expected); err != nil {
		return fail(failureVerdict(raw.Report), err)
	}
	for i := range r.Stages {
		sr := &r.Stages[i]
		n := raw.Covered[sr.Alias]
		if n == 0 || n > sr.Expected || n > raw.Checked {
			return fail(verify.Unknown, fmt.Errorf("invalid raw coverage for %s: %d", sr.Alias, n))
		}
		uncovered := sr.Expected - n
		sr.Uncovered = &uncovered
	}
	if ctx.Err() != nil {
		return fail(verify.Bounded, ctx.Err())
	}
	r.Verdict, r.Phase = verify.Exhaustive, "complete"
	return r, files, ref
}

func complete(r verify.Report, expected uint64) error {
	if r.Verdict != verify.Exhaustive {
		return fmt.Errorf("comparison returned %s after %d inputs: %s", r.Verdict, r.Checked, r.Reason)
	}
	if expected == 0 || r.Checked != expected {
		return fmt.Errorf("incomplete comparison: checked %d, expected %d", r.Checked, expected)
	}
	return nil
}

func failureVerdict(r verify.Report) verify.Verdict {
	switch r.Verdict {
	case verify.Bounded, verify.Counterexample, verify.Unsupported:
		return r.Verdict
	default:
		return verify.Unknown
	}
}
