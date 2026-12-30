package discovery

import (
	"bytes"
	"context"
	"maps"

	v "github.com/reoring/go4t/verify/discovery"
)

// Advisor belongs to one mutation run. Cache only a checked baseline, never
// a result of comparing a previous variant, or a failed discovery attempt.
type Advisor struct {
	baseline *Bundle
}

// Advice is diagnostic only: the developer, not discovery, decides whether
// a property that separated two builds was actually intended.
type Advice struct {
	Verdict    string      `json:"verdict"`
	Reason     string      `json:"reason,omitempty"`
	Baseline   string      `json:"baseline_sha256,omitempty"`
	Variant    string      `json:"variant_sha256,omitempty"`
	Candidates []Candidate `json:"candidates,omitempty"`
}

type Candidate struct {
	Formula string   `json:"formula"`
	Law     v.Law    `json:"law"`
	Witness *witness `json:"witness"`
}

// Suggest binds each baseline proof to the original program, then checks
// its transported claim against the mutant. Only a concrete lost prefix is
// a separator. In particular, a search miss or a stopped proof is not one.
func (a *Advisor) Suggest(ctx context.Context, original, variant map[string][]byte, tool string) (Advice, error) {
	limits := v.DefaultLimits()
	ctx, cancel := context.WithTimeout(ctx, limits.Timeout)
	defer cancel()
	req := Request{Tool: tool, Family: "all", Limits: limits}
	if a.baseline == nil || a.baseline.Evidence.Tool != tool || !maps.EqualFunc(original, a.baseline.Files, bytes.Equal) {
		// Own the cached bytes even when the caller reuses a source buffer.
		req.Files = make(map[string][]byte, len(original))
		for name, src := range original {
			req.Files[name] = bytes.Clone(src)
		}
		r, err := Run(ctx, req)
		if err != nil {
			return Advice{}, err
		}
		if r.Bundle == nil {
			return Advice{Verdict: r.Verdict, Reason: r.Reason, Baseline: r.Subject}, nil
		}
		a.baseline = r.Bundle
	}
	req.Files, req.Baseline = variant, a.baseline
	r, err := Run(ctx, req)
	if err != nil {
		return Advice{}, err
	}
	out := Advice{Verdict: r.Verdict, Reason: r.Reason, Baseline: a.baseline.Evidence.Subject, Variant: r.Subject}
	if r.Verdict == "LOST" {
		for _, diff := range r.Comparisons {
			if diff.Status == "LOST" && diff.Witness != nil {
				out.Candidates = append(out.Candidates, Candidate{Formula: describe(r.Selection.Schema, diff.Law), Law: diff.Law, Witness: diff.Witness})
			}
		}
	}
	return out, nil
}
