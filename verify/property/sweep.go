package property

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/guidance"
)

// Sweep measures regressions first, then up to Trials additional inputs.
// A trial may violate several checks. Only independently repeated witnesses
// are published; a later cutoff does not invalidate them.
func Sweep(ctx context.Context, p Campaign) (Harvest, error) {
	// Public callbacks can keep or edit their arguments. The typed adapter
	// below this boundary instead decodes private inputs from borrowed tapes.
	if replay := p.Replay; replay != nil {
		p.Replay = func(ctx context.Context, w decision.Witness) (Observation, error) {
			return replay(ctx, copyWitness(w))
		}
	}
	if observe := p.Observe; observe != nil {
		p.Observe = func(i int, e guidance.Example) error {
			e.Witness = copyWitness(e.Witness)
			f := &e.Feedback
			f.Sites, f.Max, f.Min = slices.Clone(f.Sites), maps.Clone(f.Max), maps.Clone(f.Min)
			return observe(i, e)
		}
	}
	if candidates := p.Candidates; candidates != nil {
		p.Candidates = func(w decision.Witness, yield func(decision.Witness) bool) error {
			return candidates(copyWitness(w), yield)
		}
	}
	return sweep(ctx, p)
}

func copyWitness(w decision.Witness) decision.Witness {
	w.Choices = slices.Clone(w.Choices)
	for i := range w.Choices {
		w.Choices[i].Options = slices.Clone(w.Choices[i].Options)
	}
	return w
}

type campaignRun struct {
	ctx  context.Context
	plan Campaign
	Harvest
}

var campaignNonRepeatable = errors.New("campaign failure set changed on confirmation")

func sweep(ctx context.Context, p Campaign) (Harvest, error) {
	r := campaignRun{ctx: ctx, plan: p}
	err := r.run()
	r.Unresolved = r.Trials - r.Accepted - r.Rejected
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		r.Completion = "CANCELED"
	case errors.Is(err, decision.ErrDrift):
		r.Completion = "REPLAY_DRIFT"
	case errors.Is(err, campaignNonRepeatable):
		r.Completion = "NON_REPEATABLE"
	case err != nil:
		r.Completion = "INVALID"
	case r.Completion == "" && r.Accepted == 0:
		r.Completion = "NO_ACCEPTED"
	case r.Completion == "":
		r.Completion = "COMPLETE"
	}
	r.Verdict = verify.Unknown
	if len(r.Findings) != 0 {
		r.Verdict = verify.Counterexample
	} else if r.Completion == "COMPLETE" {
		r.Verdict = verify.Tested
	}
	return r.Harvest, err
}

func (r *campaignRun) run() error {
	p := &r.plan
	if r.ctx == nil || strings.TrimSpace(p.Subject) == "" || strings.TrimSpace(p.Protocol) == "" || p.Replay == nil || p.Trials > 0 && p.Next == nil {
		return errors.New("campaign requires a context, subject, protocol, replay and fresh input source")
	}
	if p.Trials < 0 || p.Trials > math.MaxInt-len(p.Regressions) || p.MaxFindings <= 0 || p.ShrinkWork < 0 || p.ConfirmWork < 0 {
		return errors.New("campaign requires a positive finding limit and nonnegative, representable budgets")
	}
	if p.ShrinkWork > 0 && p.Candidates == nil {
		return errors.New("campaign shrinking requires candidates")
	}
	for i, w := range p.Regressions {
		if err := r.trial(-1, w); err != nil {
			return fmt.Errorf("campaign regression %d: %w", i+1, err)
		}
		if r.Completion != "" {
			return nil
		}
	}
	for i := range p.Trials {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		w, err := p.Next(i)
		if err == nil {
			err = r.trial(i, w)
		}
		if err != nil {
			return fmt.Errorf("campaign trial %d (input index %d): %w", len(p.Regressions)+i+1, i, err)
		}
		if r.Completion != "" {
			return nil
		}
	}
	return r.ctx.Err()
}

// Charge the selected counter only after checking attribution. Replay owns
// strict decoding and Finish. Detach IDs before another call can reuse them.
func (r *campaignRun) replay(w decision.Witness, calls *int) (Observation, error) {
	if err := r.ctx.Err(); err != nil {
		return Observation{}, err
	}
	if w.Subject != r.plan.Subject || w.Protocol != r.plan.Protocol || w.Choices == nil {
		return Observation{}, decision.ErrDrift
	}
	(*calls)++
	o, err := r.plan.Replay(r.ctx, w)
	if stopped := r.ctx.Err(); stopped != nil {
		return Observation{}, stopped
	}
	if err != nil {
		return Observation{}, err
	}
	var ids []verify.FailureID
	for _, id := range o.Failures {
		if o.Rejected || !id.Valid() {
			return Observation{}, errors.New("campaign failure requires an accepted input and a valid identity")
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	o.Failures = ids
	return o, nil
}

func (r *campaignRun) trial(index int, w decision.Witness) error {
	o, err := r.replay(w, &r.Trials)
	if err != nil {
		return err
	}
	if o.Rejected {
		r.Rejected++
		return nil
	}
	r.Accepted++
	if index >= 0 && r.plan.Observe != nil {
		if err := r.plan.Observe(index, guidance.Example{Witness: w, Feedback: o.Feedback}); err != nil {
			return fmt.Errorf("observe: %w", err)
		}
		if err := r.ctx.Err(); err != nil {
			return err
		}
	}
	if len(o.Failures) == 0 {
		return nil
	}

	// Reserve all simultaneous primary findings before any probe can use
	// their slots. Only the first measured occurrence starts a reduction.
	first := len(r.Findings)
	if _, err := r.record(w, o.Failures, nil); err != nil || r.Completion != "" {
		return err
	}
	if r.plan.ShrinkWork > 0 {
		for i := first; i < len(r.Findings); i++ {
			if err := r.reduce(&r.Findings[i]); err != nil || r.Completion != "" {
				return err
			}
		}
	}
	if r.plan.FirstFailure {
		r.Completion = "FIRST_FAILURE"
	}
	return nil
}

func findingIndex(fs []Finding, id verify.FailureID) int {
	for i := range fs {
		if fs[i].ID == id {
			return i
		}
	}
	return -1
}

// A target identifies a probe, never a measured occurrence. One independent
// execution of this exact tape must confirm the whole set, regardless of order.
func (r *campaignRun) record(w decision.Witness, ids []verify.FailureID, target *Finding) (bool, error) {
	reduces := target != nil && slices.Contains(ids, target.ID)
	var novel []verify.FailureID
	for _, id := range ids {
		if i := findingIndex(r.Findings, id); i >= 0 {
			if target == nil {
				r.Findings[i].Count++
			}
		} else if target == nil || findingIndex(r.Secondary, id) < 0 {
			novel = append(novel, id)
		}
	}
	if !reduces && len(novel) == 0 {
		return false, nil
	}
	if r.Confirmations == r.plan.ConfirmWork {
		r.Completion = "CONFIRM_BUDGET"
		return false, nil
	}
	again, err := r.replay(w, &r.Confirmations)
	if err != nil {
		return false, fmt.Errorf("confirmation %d: %w", r.Confirmations, err)
	}
	if len(again.Failures) != len(ids) {
		return false, campaignNonRepeatable
	}
	for _, id := range ids {
		if !slices.Contains(again.Failures, id) {
			return false, campaignNonRepeatable
		}
	}
	if reduces {
		reduced := copyWitness(w)
		target.Reduced = &reduced
	}
	for _, id := range novel {
		f := Finding{ID: id, Original: copyWitness(w), FirstSeen: r.Trials}
		if target == nil {
			// Promotion uses the newly confirmed measured witness, not the probe.
			if i := findingIndex(r.Secondary, id); i >= 0 {
				r.Secondary = slices.Delete(r.Secondary, i, i+1)
			}
			f.Count = 1
			r.Findings = append(r.Findings, f)
		} else {
			r.Secondary = append(r.Secondary, f)
		}
		if len(r.Findings)+len(r.Secondary) == r.plan.MaxFindings {
			r.Completion = "MAX_FINDINGS"
			break
		}
	}
	return reduces, nil
}

// Restart only for a confirmed smaller witness of the target. Secondary
// findings never start nested searches or consume the target's place.
func (r *campaignRun) reduce(f *Finding) error {
	current := f.Original
	for {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		var changed bool
		var probeErr error
		err := r.plan.Candidates(current, func(w decision.Witness) bool {
			if r.Probes == r.plan.ShrinkWork {
				r.Completion = "SHRINK_BUDGET"
				return false
			}
			var o Observation
			o, probeErr = r.replay(w, &r.Probes)
			if probeErr == nil {
				changed, probeErr = r.record(w, o.Failures, f)
			}
			return probeErr == nil && !changed && r.Completion == ""
		})
		if err != nil || probeErr != nil {
			return fmt.Errorf("shrinking %s: %w", f.ID.Property, errors.Join(probeErr, err))
		}
		if !changed || r.Completion != "" {
			return r.ctx.Err()
		}
		current = *f.Reduced
	}
}
