package verification

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

func progressEvidence(ctx context.Context, dir string, req ProgressRequest, plan progressPlan) (ProgressReport, *temporal.Lasso, error) {
	var r ProgressReport
	if req.Contract != nil {
		if req.Contract.Target != req.Name {
			return r, nil, fmt.Errorf("contract target %q does not match %q", req.Contract.Target, req.Name)
		}
		if err := req.Contract.ValidateSelectors(plan.Events); err != nil {
			return r, nil, err
		}
	}
	env, err := modelEnvironment(ctx, dir)
	if err != nil {
		return r, nil, err
	}
	opts := req.Options
	r.Property, r.Mode, r.Alphabet = req.Name, req.Mode, plan.Events
	r.Fairness, r.Candidates = opts.Fairness, opts.Candidates
	// Search, replay and an optional suggestion ask the same main question.
	r.Subject = progressFingerprint(&r, "go4t-progress-v1", req.Tool, req.SourceDigest, string(env),
		strconv.Itoa(opts.States), strconv.Itoa(opts.Depth), strconv.Itoa(opts.Edges), opts.Timeout.String())
	if req.Contract != nil {
		r.Contract = contract.NewReport(req.Contract, req.Tool, "explore")
		r.Contract.SubjectSHA256 = r.Subject
	}
	if req.Replay == nil {
		return r, nil, nil
	}
	lasso, err := readProgressLasso(req.Replay, &r)
	return r, lasso, err
}

// Bind the same question to the subject and the witness. An empty name is
// not an event, so moving a label between lists changes the fingerprint.
func progressFingerprint(r *ProgressReport, parts ...string) string {
	parts = append(parts, r.Property, r.Mode)
	for _, names := range [][]string{r.Alphabet, r.Candidates, r.Fairness.Weak, r.Fairness.Strong} {
		parts = append(parts, "")
		parts = append(parts, names...)
	}
	return contract.Fingerprint(parts...)
}

func progressTrace(r *ProgressReport, subject string, l *temporal.Lasso) string {
	var digest string
	if r.Contract != nil {
		digest = r.Contract.ContractSHA256
	}
	return progressFingerprint(r, "go4t-progress-lasso-v1", subject, digest, strconv.Itoa(l.PendingFrom),
		contract.Fingerprint(l.Prefix...), contract.Fingerprint(l.Loop...))
}

func readProgressLasso(data []byte, r *ProgressReport) (*temporal.Lasso, error) {
	// Decode the full report strictly, distinguishing required zero-valued
	// fields (in particular a trigger at the initial state) from omissions.
	var old struct {
		ProgressReport
		Checked     *uint64            `json:"checked"`
		Transitions *uint64            `json:"transitions"`
		Fairness    *temporal.Fairness `json:"fairness"`
		Witness     *struct {
			temporal.Witness
			PendingFrom *int `json:"pending_from"`
		} `json:"witness"`
	}
	if err := contract.DecodeStrict(data, &old); err != nil {
		return nil, fmt.Errorf("invalid progress replay: %w", err)
	}
	w := old.Witness
	if old.Verdict != verify.Counterexample || w == nil || old.Checked == nil || old.Transitions == nil || old.Fairness == nil {
		return nil, errors.New("expected a progress COUNTEREXAMPLE report with witness")
	}
	if old.Property != r.Property || old.Mode != r.Mode || !slices.Equal(old.Alphabet, r.Alphabet) ||
		!slices.Equal(old.Fairness.Weak, r.Fairness.Weak) || !slices.Equal(old.Fairness.Strong, r.Fairness.Strong) ||
		!slices.Equal(old.Candidates, r.Candidates) {
		return nil, errors.New("progress: replay requires the original property, fairness mode and strengths, candidates and event alphabet")
	}
	if a, b := old.Contract, r.Contract; a != nil || b != nil {
		if a == nil || b == nil || a.Trace != nil || a.Version != b.Version || a.Scope != b.Scope ||
			a.Target != b.Target || a.Tool != b.Tool || a.SubjectSHA256 != old.Subject || old.Subject != r.Subject ||
			a.ContractSHA256 != b.ContractSHA256 || a.Gate != contract.Blocked {
			return nil, errors.New("progress: replay requires the original subject, limits and contract")
		}
	}
	if w.Prefix == nil || len(w.Loop) == 0 || w.PendingFrom == nil || *w.PendingFrom < 0 || *w.PendingFrom > len(w.Prefix) {
		return nil, errors.New("progress: invalid witness prefix, loop or pending_from")
	}
	w.Lasso.PendingFrom = *w.PendingFrom
	// A corrected model may have a different subject. Check the saved
	// digest against its own subject, then send only the path to the driver.
	if !contract.ValidSHA256(old.Subject) || old.TraceDigest != progressTrace(r, old.Subject, &w.Lasso) {
		return nil, errors.New("progress: invalid replay trace digest")
	}
	for _, name := range w.Prefix {
		if !slices.Contains(r.Alphabet, name) {
			return nil, fmt.Errorf("progress: invalid prefix event %q", name)
		}
	}
	terminal := w.Loop[0] == temporal.Terminal
	if terminal && w.Kind != "DEADLOCK" || !terminal && w.Kind != "LIVELOCK" {
		return nil, errors.New("progress: inconsistent witness kind")
	}
	for _, name := range w.Loop {
		if terminal && name != temporal.Terminal || !terminal && !slices.Contains(r.Alphabet, name) {
			return nil, fmt.Errorf("progress: invalid loop event %q", name)
		}
	}
	return &w.Lasso, nil
}

func finishProgress(req ProgressRequest, r *ProgressReport) {
	if r.Verdict == verify.Counterexample {
		r.TraceDigest = progressTrace(r, r.Subject, &r.Witness.Lasso)
	}
	c := r.Contract
	if c == nil {
		return
	}
	contract.Evaluate(req.Contract, c, r.Verdict)
	for _, name := range r.Alphabet {
		if !slices.Contains(req.Options.Fairness.Weak, name) && !slices.Contains(req.Options.Fairness.Strong, name) {
			continue
		}
		if !slices.ContainsFunc(c.Dependencies, func(d contract.Dependency) bool { return d.Event == name }) {
			c.Gate = contract.Blocked
			c.Reasons = append(c.Reasons, fmt.Sprintf("fairness action %q: missing event-specific assumption", name))
		}
	}
}
