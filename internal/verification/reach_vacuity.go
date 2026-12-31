package verification

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/reach"
)

// VacuityReport has a distinct scope and pin. Ordinary reach evidence does
// not assert anything about the whole type or any transition edit.
type VacuityReport struct {
	reach.VacuityReport
	Subject    string        `json:"subject_sha256"`
	Alphabet   []string      `json:"alphabet"`
	StateLimit int           `json:"state_limit"`
	DepthLimit int           `json:"depth_limit"`
	Timeout    time.Duration `json:"timeout"`
	Invariant  string        `json:"invariant"`
}

func AnalyzeVacuity(ctx context.Context, req ReachRequest, invariant string, sensitivity bool) (VacuityReport, error) {
	var r VacuityReport
	if invariant == "" {
		return r, errors.New("vacuity requires an invariant")
	}
	plan, err := resolveReach(req, invariant)
	if err != nil {
		return r, err
	}
	base, data, err := executeReach(ctx, req, plan, sensitivity)
	if err != nil {
		return r, err
	}
	r.Invariant, r.Subject, r.Alphabet = invariant, base.Subject, base.Alphabet
	r.StateLimit, r.DepthLimit, r.Timeout = base.StateLimit, base.DepthLimit, base.Timeout
	if data == nil {
		r.Traversal, r.Reason, r.Reach = base.Traversal, base.Reason, base.Report
		r.Safety = reach.Result{Kind: reach.Always, Status: reach.Bounded}
		r.Domain.Limit = reach.DomainLimit
		if sensitivity {
			sites := make(map[string]reach.SiteSensitivity, len(plan.sites))
			for _, site := range plan.sites {
				sites[site.name] = reach.SiteSensitivity{}
			}
			r.Sensitivity = &reach.Sensitivity{Limit: reach.EditLimit, WorkLimit: reach.SensitivityWorkLimit, Sites: sites}
		}
		return r, nil
	}
	if err := contract.DecodeStrict(data, &r.VacuityReport); err != nil {
		return r, fmt.Errorf("invalid vacuity evidence: %w", err)
	}
	base.Report = r.Reach
	if err := validateReach(base, plan); err != nil {
		return r, err
	}
	return r, validateVacuity(r.VacuityReport, plan, sensitivity)
}

func validateVacuity(r reach.VacuityReport, plan reachPlan, sensitivity bool) error {
	d, safe := r.Domain, r.Safety
	switch r.Traversal {
	case verify.Exhaustive:
		if r.Reason != "" || r.Reach.Traversal != verify.Exhaustive || d.Class == "" {
			return errors.New("incomplete vacuity analysis")
		}
	case verify.Bounded, verify.Unknown, verify.Unsupported:
		if r.Reason == "" {
			return errors.New("missing vacuity diagnostic")
		}
	default:
		return errors.New("invalid vacuity traversal")
	}
	if d.Limit != reach.DomainLimit || d.Checked < 0 || d.Checked > min(plan.size, d.Limit) || d.Hits < 0 || d.Hits > d.Checked {
		return errors.New("invalid vacuity domain counts")
	}
	if d.Class != "" {
		valid := d.Class == reach.DomainValid && d.Hits == d.Checked || d.Class == reach.DomainUnsat && d.Hits == 0 ||
			d.Class == reach.Nontrivial && d.Hits > 0 && d.Hits < d.Checked
		if d.Checked != plan.size || !valid || r.Reach.States > uint64(plan.size) {
			return errors.New("invalid vacuity domain class")
		}
	}
	if safe.Kind != reach.Always || safe.Checks != r.Reach.States || safe.Hits > safe.Checks || safe.Status == "" ||
		safe.Witness != nil && (safe.Witness.Events == nil || safe.Witness.Run != "" || safe.Witness.Observation != 0) {
		return errors.New("invalid vacuity safety coverage")
	}
	if r.Reach.Traversal == verify.Exhaustive {
		pass := safe.Hits == safe.Checks
		if safe.Witness == nil || safe.Witness.Hit != pass || pass && safe.Status != reach.Satisfied || !pass && safe.Status != reach.Violated {
			return errors.New("invalid vacuity safety result")
		}
	}
	if sensitivity != (r.Sensitivity != nil) {
		return errors.New("missing or unexpected sensitivity evidence")
	}
	if sensitivity {
		return validateSensitivity(r, plan)
	}
	return nil
}

func validateSensitivity(r reach.VacuityReport, plan reachPlan) error {
	s := r.Sensitivity
	if s.Limit != reach.EditLimit || s.WorkLimit != reach.SensitivityWorkLimit || s.Edits < 0 || s.Edits > s.Limit ||
		s.ChangedReachSet < 0 || s.ChangedReachSet > s.ReachedDifference || s.ReachedDifference > s.Edits ||
		s.SafeSatisfied < 0 || s.SafeSatisfied > s.Edits || s.SafeViolated != s.Edits-s.SafeSatisfied || len(s.Sites) != len(plan.sites) {
		return errors.New("invalid sensitivity counts")
	}
	if r.Traversal == verify.Exhaustive {
		// Every admitted baseline edge has exactly Size-1 alternatives, even
		// when one or both destinations receive no occurrence credit.
		n := uint64(plan.size)
		possible := n * uint64(len(plan.model.Events)) * (n - 1)
		if uint64(s.ReachedDifference) != r.Reach.Edges*(n-1) || uint64(s.Edits) > possible ||
			plan.model.Allowed == "" && uint64(s.Edits) != possible {
			return errors.New("incomplete sensitivity traversal")
		}
	}
	for _, site := range plan.sites {
		v, ok := s.Sites[site.name]
		guard := site.kind == reach.Always || site.kind == reach.AlwaysOrUnreachable
		if !ok || v.Active < 0 || v.Active > s.Edits || v.Hit < 0 || v.Hit > v.Active || v.Violated < 0 || v.Violated > s.Edits ||
			guard && (v.Vacuous != s.Edits-v.Active || v.Violated > v.Active) || !guard && v.Vacuous != 0 {
			return fmt.Errorf("invalid sensitivity evidence for %q", site.name)
		}
	}
	return nil
}
