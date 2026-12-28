package contract

import (
	"fmt"
	"strings"

	"github.com/reoring/go4t/verify"
)

// Evaluate reduces the validated input and the engine's independent results.
// Rebuild the derived fields even on failure: a refutation must stay visible
// alongside a counterexample, a partial comparison or another open claim.
func Evaluate(in *Input, report *Report, verdict verify.Verdict) {
	report.Gate = Blocked
	report.Reasons = nil
	report.Dependencies = nil
	if !verdict.Success() {
		report.Reasons = append(report.Reasons, fmt.Sprintf("verification did not succeed: %q", verdict))
	}
	if in == nil {
		report.Reasons = append(report.Reasons, "missing contract")
		return
	}
	if report.Version != Version || in.Version != Version || strings.TrimSpace(report.Tool) == "" ||
		in.Target == "" || report.Target != in.Target || in.checkScope(report.Scope) != nil ||
		!ValidSHA256(report.SubjectSHA256) || !ValidSHA256(report.ContractSHA256) || report.ContractSHA256 != in.Digest ||
		len(in.Projection) == 0 && len(in.Assumptions) == 0 {
		report.Reasons = append(report.Reasons, "invalid contract report identity")
	}
	report.checkProjection(in.Projection)
	report.matchDependencies(in)
	if len(report.Reasons) == 0 {
		report.Gate = Ready
	}
}

// The raw verifier checks the domain size and witnesses. Here require exactly
// the requested results, in declaration order, over one complete product.
func (r *Report) checkProjection(claims []Projection) {
	if len(r.Projection) > len(claims) {
		r.Reasons = append(r.Reasons, "unexpected projection results")
	}
	var checked uint64
	for i, claim := range claims {
		if i >= len(r.Projection) {
			r.Reasons = append(r.Reasons, fmt.Sprintf("projection %q: missing result", claim.ID))
			continue
		}
		p := &r.Projection[i]
		switch {
		case p.ID != claim.ID || p.Stage != claim.Stage:
			r.Reasons = append(r.Reasons, fmt.Sprintf("projection %q: wrong claim or stage", claim.ID))
		case p.Verdict != verify.Exhaustive:
			r.Reasons = append(r.Reasons, fmt.Sprintf("projection %q: not exhaustive (%q)", claim.ID, p.Verdict))
		case p.Checked == 0 || p.True > p.Checked || p.False != p.Checked-p.True || checked != 0 && checked != p.Checked:
			r.Reasons = append(r.Reasons, fmt.Sprintf("projection %q: incomplete counts", claim.ID))
		default:
			checked = p.Checked
		}
	}
}

func (r *Report) matchDependencies(in *Input) {
	if len(in.Assumptions) != 0 {
		r.Dependencies = make([]Dependency, len(in.Assumptions))
	}
	byID := make(map[string]*Dependency)
	for i, a := range in.Assumptions {
		r.Dependencies[i] = Dependency{Assumption: a, Status: "OPEN"}
		if len(in.Receipts) != 0 {
			byID[a.ID] = &r.Dependencies[i]
		}
	}
	for _, observation := range in.Receipts {
		d := byID[observation.Assumption] // Load rejects undeclared IDs.
		if d.Evidence == nil || *d.Evidence != observation.Pins || observation.SubjectSHA256 != r.SubjectSHA256 ||
			observation.ContractSHA256 != in.Digest || observation.ContractSHA256 != r.ContractSHA256 {
			d.Stale = append(d.Stale, observation)
			if d.Evidence != nil && d.Status == "OPEN" {
				d.Status = "STALE"
			}
			continue
		}
		d.Receipts = append(d.Receipts, observation)
		if d.Status != "REFUTED" {
			d.Status = observation.Outcome
		}
	}
	for i := range r.Dependencies {
		d := &r.Dependencies[i]
		if d.Status != "SUPPORTED" {
			r.Reasons = append(r.Reasons, fmt.Sprintf("assumption %q: %s", d.ID, d.Status))
		}
	}
}
