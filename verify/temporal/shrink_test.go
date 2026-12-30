package temporal_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/shrink"
	"github.com/reoring/go4t/verify/temporal"
)

func TestShrinkFairLasso(t *testing.T) {
	const (
		start = iota
		queued
		home
		away
		done
	)
	const (
		idle = iota
		submit
		dispatch
		toggle
		poll
		deliver
	)
	// Dispatch forgets whether there was a request. A fair loop must
	// leave home to disable delivery, but only a poll at home earns credit.
	m := temporal.Model[int]{
		Names:   []string{"idle", "submit", "dispatch", "toggle", "poll", "deliver"},
		Trigger: func(s int) bool { return s == queued },
		Goal:    func(s int) bool { return s == done },
		Allowed: func(s, e int) bool {
			switch e {
			case idle:
				return true
			case submit:
				return s == start
			case dispatch:
				return s == queued || s == start
			case toggle, poll:
				return s == home || s == away
			default:
				return s == home
			}
		},
		Step: func(s, e int) int {
			switch e {
			case submit:
				return queued
			case dispatch:
				return home
			case toggle:
				return home + away - s
			case deliver:
				return done
			}
			return s
		},
		Taken: func(s, e, next int) bool { return e != poll || s == home },
	}
	original := temporal.Lasso{
		Prefix: []string{"idle", "idle", "submit", "dispatch", "poll", "idle"}, PendingFrom: 3,
		Loop: []string{"idle", "poll", "toggle", "poll", "toggle", "idle"},
	}
	fair := temporal.Fairness{Weak: []string{"deliver"}, Strong: []string{"poll"}}
	reduce := func(l temporal.Lasso) (shrink.Result[temporal.Lasso], error) {
		return temporal.Shrink(context.Background(), m, temporal.Options{Replay: &l, Fairness: fair}, "dispatcher", "respond", 128)
	}
	got, err := reduce(original)
	l := got.Witness
	t.Logf("fair lasso: %d -> %d events in %d probes", len(original.Prefix)+len(original.Loop), len(l.Prefix)+len(l.Loop), got.Calls)
	wantID := verify.FailureID{Domain: "temporal", Property: "respond", Kind: "LIVELOCK"}
	if err != nil || !got.Minimal || got.Assessment.Subject != "dispatcher" || got.Assessment.Failure != wantID ||
		l.PendingFrom != 1 || !slices.Equal(l.Prefix, []string{"submit", "dispatch"}) || !slices.Equal(l.Loop, []string{"poll", "toggle", "toggle"}) {
		t.Fatalf("fair reduction: %+v, %v", got, err)
	}
	r := temporal.Check(m, temporal.Options{Replay: &l, Fairness: fair})
	want := []temporal.Analysis{{Action: "poll", Enabled: "intermittent", Taken: 1}, {Action: "deliver", Enabled: "intermittent"}}
	if r.Verdict != verify.Counterexample || r.Witness == nil || !slices.Equal(r.Witness.Analysis, want) {
		t.Fatalf("replay: %+v, witness %+v", r, r.Witness)
	}
	for _, tc := range []struct {
		name string
		bad  temporal.Lasso
	}{
		{"no trigger", temporal.Lasso{Prefix: []string{"dispatch"}, Loop: l.Loop}},
		{"stale offset", temporal.Lasso{Prefix: l.Prefix, PendingFrom: 2, Loop: l.Loop}},
		{"open loop", temporal.Lasso{Prefix: l.Prefix, PendingFrom: 1, Loop: l.Loop[:2]}},
		{"continuously enabled delivery", temporal.Lasso{Prefix: l.Prefix, PendingFrom: 1, Loop: l.Loop[:1]}},
		{"only prefix credit", temporal.Lasso{Prefix: original.Prefix, PendingFrom: 3, Loop: []string{"toggle", "poll", "toggle"}}},
		{"unknown after blocked step", temporal.Lasso{Prefix: []string{"poll", "missing"}, Loop: l.Loop}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if bad, err := reduce(tc.bad); err == nil || bad.Minimal || bad.Calls > 1 {
				t.Fatalf("accepted invalid original: %+v, %v", bad, err)
			}
		})
	}
}

func TestShrinkPendingAfterEarlierGoal(t *testing.T) {
	m := temporal.Model[int]{
		Names:   []string{"advance", "idle", "wait"},
		Trigger: func(s int) bool { return s == 0 || s == 2 },
		Goal:    func(s int) bool { return s == 1 },
		Allowed: func(s, e int) bool { return e != 2 || s == 3 },
		Step: func(s, e int) int {
			if e == 0 {
				return s + 1
			}
			return s
		},
	}
	l := temporal.Lasso{Prefix: []string{"idle", "advance", "advance", "advance"}, PendingFrom: 3, Loop: []string{"wait"}}
	got, err := temporal.Shrink(context.Background(), m, temporal.Options{Replay: &l}, "counter", "respond", 32)
	if err != nil || !got.Minimal || got.Witness.PendingFrom != 2 || !slices.Equal(got.Witness.Prefix, l.Prefix[1:]) {
		t.Fatalf("lost transient second trigger: %+v, %v", got, err)
	}
}

func TestShrinkDeadlock(t *testing.T) {
	m := temporal.Model[bool]{
		Names:   []string{"idle", "stop"},
		Trigger: func(bool) bool { return true },
		Goal:    func(bool) bool { return false },
		Allowed: func(stopped bool, e int) bool { return !stopped },
		Step:    func(stopped bool, e int) bool { return e == 1 },
	}
	l := temporal.Lasso{Prefix: []string{"idle", "stop"}, Loop: []string{temporal.Terminal, temporal.Terminal}}
	opts := temporal.Options{Replay: &l}
	var previous verify.Assessment
	for _, fair := range []temporal.Fairness{{}, {Strong: []string{"stop"}}} {
		opts.Fairness = fair
		got, err := temporal.Shrink(context.Background(), m, opts, "switch", "respond", 16)
		if err != nil || !got.Minimal || got.Assessment.Failure.Kind != "DEADLOCK" || got.Assessment.Protocol == previous.Protocol ||
			!slices.Equal(got.Witness.Prefix, []string{"stop"}) || !slices.Equal(got.Witness.Loop, []string{temporal.Terminal}) {
			t.Fatalf("deadlock under %+v: %+v, %v", fair, got, err)
		}
		previous = got.Assessment
	}
	l.Prefix = nil
	if got, err := temporal.Shrink(context.Background(), m, opts, "switch", "respond", 16); err == nil || got.Minimal {
		t.Fatalf("accepted terminal with allowed events: %+v, %v", got, err)
	}
}

func TestShrinkLassoBounds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	steps := 0
	m := temporal.Model[bool]{
		Names:   []string{"idle", "arrive"},
		Trigger: func(s bool) bool { return s },
		Goal:    func(bool) bool { return false },
		Step:    func(s bool, e int) bool { steps++; return s || e == 1 },
	}
	l := temporal.Lasso{Prefix: []string{"idle", "arrive"}, PendingFrom: 2, Loop: []string{"idle"}}
	opts := temporal.Options{Replay: &l, Timeout: time.Minute}
	got, err := temporal.Shrink(ctx, m, opts, "counter", "respond", 1)
	if !errors.Is(err, shrink.ErrBudget) || got.Minimal || got.Calls != 1 || steps != 3 {
		t.Fatalf("unbudgeted steps: %+v steps=%d, %v", got, steps, err)
	}
	got, err = temporal.Shrink(ctx, m, opts, "counter", "respond", 3)
	if !errors.Is(err, shrink.ErrBudget) || got.Minimal || got.Calls != 3 || got.Witness.PendingFrom != 1 || !slices.Equal(got.Witness.Prefix, l.Prefix[1:]) {
		t.Fatalf("lost accepted offset at budget: %+v, %v", got, err)
	}
	steps = 0
	m.Step = func(s bool, e int) bool { steps++; cancel(); return s || e == 1 }
	got, err = temporal.Shrink(ctx, m, opts, "counter", "respond", 16)
	if !errors.Is(err, context.Canceled) || got.Minimal || got.Calls != 1 || steps != 1 {
		t.Fatalf("canceled replay: %+v steps=%d, %v", got, steps, err)
	}
}
