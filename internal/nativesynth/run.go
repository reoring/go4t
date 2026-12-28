package nativesynth

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/extract"
	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/native"
	"github.com/reoring/go4t/internal/nativebind"
	"github.com/reoring/go4t/internal/synth"
	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify"
)

type Request struct {
	Input, Against, Function string
	Source, Domain           []byte
	Limit                    uint64
	AutoPlan                 bool
	Contract                 *contract.Input
	Tool                     string
	Timeout                  time.Duration
}

type StageReport struct {
	Alias     string            `json:"alias"`
	Target    string            `json:"target"`
	Axes      []string          `json:"axes"`
	Expected  uint64            `json:"expected"`
	Synthesis string            `json:"synthesis"`
	Plan      *synth.PlanReport `json:"plan,omitempty"`
	Core      *verify.Report    `json:"core,omitempty"`
	Uncovered *uint64           `json:"uncovered,omitempty"`
}

// Report separates proving the authored equations, validating the lowering,
// and comparing raw Go inputs. The outer verdict refers to the weakest gate.
type Report struct {
	Function    string                   `json:"function"`
	Verdict     verify.Verdict           `json:"verdict"`
	Phase       string                   `json:"phase"`
	Reason      string                   `json:"reason,omitempty"`
	Synthesis   string                   `json:"synthesis,omitempty"`
	Build       map[string]string        `json:"build,omitempty"`
	Reference   string                   `json:"reference_sha256,omitempty"`
	Unused      []string                 `json:"unused,omitempty"`
	Domain      *native.Domain           `json:"domain,omitempty"`
	Stages      []StageReport            `json:"stages,omitempty"`
	Obligations []synth.ObligationReport `json:"obligations,omitempty"`
	Raw         *native.RawEvidence      `json:"raw,omitempty"`
	Digests     map[string]string        `json:"sha256,omitempty"`
	Contract    *contract.Report         `json:"contract,omitempty"`

	upstreamPath, upstreamDigest string
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

// A failed claim says nothing about Go execution and does not undo the
// defining proofs. Only a confirmed refutation can yield COUNTEREXAMPLE.
func synthesisFailure(err error) (phase, status string, verdict verify.Verdict) {
	var failure *synth.Failure
	if errors.As(err, &failure) {
		verdict = verify.Unknown
		if failure.Outcome == string(verify.Unsupported) {
			verdict = verify.Unsupported
		}
		if failure.Phase == "obligations" {
			if !failure.Defined {
				return failure.Phase, "", verdict
			}
			if failure.Outcome == string(verify.Counterexample) {
				verdict = verify.Counterexample
			}
			return failure.Phase, "SYNTHESIZED", verdict
		}
		return failure.Phase, string(verdict), verdict
	}

	// Legacy analysis diagnostics predate typed synthesis failures.
	for _, kind := range []string{"CONFLICT", "UNDERSPECIFIED", "UNSUPPORTED", "UNKNOWN"} {
		if strings.Contains(err.Error(), kind+":") {
			if kind == "UNSUPPORTED" {
				return "synthesis", kind, verify.Unsupported
			}
			return "synthesis", kind, verify.Unknown
		}
	}
	return "synthesis", "", verify.Unknown
}

func (r *Report) recordStage(s native.Stage, evidence synth.Evidence, err error, qualified bool) {
	status := "SYNTHESIZED"
	if err != nil {
		if evidence.Plan == nil && len(evidence.Obligations) == 0 {
			return
		}
		_, status, _ = synthesisFailure(err)
	}
	r.Stages = append(r.Stages, StageReport{
		Alias: s.Alias, Target: s.Target, Axes: s.Axes, Expected: 1 << len(s.Axes),
		Synthesis: status, Plan: evidence.Plan,
	})
	if qualified {
		for i := range evidence.Obligations {
			claim := &evidence.Obligations[i]
			claim.Name = s.Alias + "." + claim.Name
			for j, name := range claim.Dependencies {
				claim.Dependencies[j] = s.Alias + "." + name
			}
		}
	}
	if len(r.Obligations) == 0 {
		r.Obligations = evidence.Obligations
	} else {
		r.Obligations = append(r.Obligations, evidence.Obligations...)
	}
}

// Run leaves all files private until both comparisons have finished. The CLI
// checks the reference again immediately before publishing the review bundle.
func Run(ctx context.Context, req Request) (Report, map[string][]byte, *native.Reference) {
	r := Report{Function: req.Function, Phase: "synthesis", Verdict: verify.Unknown}
	if req.Contract != nil {
		r.Contract = contract.NewReport(req.Contract, req.Tool, "native")
	}
	fail := func(v verify.Verdict, err error) (Report, map[string][]byte, *native.Reference) {
		r.Verdict, r.Reason = v, err.Error()
		if ctx.Err() != nil {
			r.Verdict, r.Reason = verify.Bounded, ctx.Err().Error()
		}
		if r.Contract != nil && r.Contract.SubjectSHA256 != "" {
			contract.Evaluate(req.Contract, r.Contract, r.Verdict)
		}
		return r, nil, nil
	}
	p, err := r.assemble(req)
	if err != nil {
		var verdict verify.Verdict
		r.Phase, r.Synthesis, verdict = synthesisFailure(err)
		return fail(verdict, err)
	}
	r.Synthesis = "SYNTHESIZED"
	files := make(map[string][]byte, len(p.Stages)+1)
	for i, s := range p.Stages {
		files[fmt.Sprintf("stage%d.gt", i)] = s.Source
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
	if req.Contract != nil {
		names := make([]string, len(p.Stages))
		for i := range p.Stages {
			names[i] = p.Stages[i].Alias
		}
		if err := req.Contract.ValidateSelectors(names); err != nil {
			return fail(verify.Unsupported, err)
		}
		p.Projection = slices.Clone(req.Contract.Projection)
	}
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
	if len(p.Projection) != 0 {
		if err := nativebind.CheckProjectionBudget(p, domain.Expected); err != nil {
			return fail(verify.Bounded, err)
		}
	}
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
	if r.Contract != nil {
		r.Contract.SubjectSHA256 = req.subject(ref, &r)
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
	if r.Contract != nil {
		r.Contract.Projection, raw.Projection = raw.Projection, nil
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
	if r.Contract != nil {
		r.Phase = "projection"
		for _, pr := range r.Contract.Projection {
			if err := complete(pr.Report, domain.Expected); err != nil {
				return fail(failureVerdict(pr.Report), fmt.Errorf("projection %s: %w", pr.ID, err))
			}
		}
		contract.Evaluate(req.Contract, r.Contract, r.Verdict)
		if r.Contract.Gate != contract.Ready {
			r.Phase, r.Reason = "contract", strings.Join(r.Contract.Reasons, "; ")
			return r, nil, ref
		}
		r.Phase = "complete"
	}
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
