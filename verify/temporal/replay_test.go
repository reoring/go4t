package temporal

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestReplayPendingOffset(t *testing.T) {
	m := Model[int]{
		Names:   []string{"advance", "wait"},
		Trigger: func(s int) bool { return s == 0 || s == 2 },
		Goal:    func(s int) bool { return s == 1 },
		Step: func(s, event int) int {
			if event == 0 {
				return (s + 1) % 4
			}
			return s
		},
	}
	prefix := []string{"advance", "advance", "advance"}
	wait := []string{"wait"}
	for _, tc := range []struct {
		name    string
		lasso   Lasso
		violate bool
	}{
		{"initial", Lasso{Loop: wait}, true},
		{"previously fulfilled", Lasso{Prefix: prefix, Loop: wait}, false},
		{"transient second trigger", Lasso{Prefix: prefix, PendingFrom: 2, Loop: wait}, true},
		{"trigger at entry", Lasso{Prefix: prefix[:2], PendingFrom: 2, Loop: wait}, true},
		{"no trigger at offset", Lasso{Prefix: prefix, PendingFrom: 3, Loop: wait}, false},
		{"open loop", Lasso{Prefix: prefix, PendingFrom: 2, Loop: []string{"advance"}}, false},
		{"goal inside closed loop", Lasso{Loop: []string{"advance", "advance", "advance", "advance"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, err := replay(context.Background(), m, actions{}, fairness{}, tc.lasso)
			if err != nil || (w != nil) != tc.violate {
				t.Fatalf("replay = %+v, %v; want violation %t", w, err, tc.violate)
			}
			if w != nil && (w.Prefix == nil || !slices.Equal(w.Prefix, tc.lasso.Prefix) || w.PendingFrom != tc.lasso.PendingFrom) {
				t.Fatalf("lost prefix or pending offset: %+v", w)
			}
		})
	}
	m.Goal = func(s int) bool { return s == 2 }
	if w, err := replay(context.Background(), m, actions{}, fairness{}, Lasso{Prefix: prefix, PendingFrom: 2, Loop: wait}); err != nil || w != nil {
		t.Fatalf("goal at the trigger should discharge it: %+v, %v", w, err)
	}
}

func TestReplayLoopCredit(t *testing.T) {
	// Deliver can reach the goal only from 0. Its occurrence at 1 is a miss.
	m := Model[int]{
		Names:   []string{"toggle", "observe", "deliver", "absent"},
		Trigger: func(s int) bool { return s == 0 },
		Goal:    func(s int) bool { return s == 2 },
		Allowed: func(s, e int) bool { return e != 3 },
		Taken:   func(s, e, next int) bool { return e != 2 || s == 0 },
		Step: func(s, e int) int {
			switch {
			case e == 0:
				return 1 - s
			case e == 2 && s == 0:
				return 2
			}
			return s
		},
	}
	a := actions{names: m.Names[1:], bits: []uint64{0, bit(0), bit(1), bit(2)}}
	l := Lasso{Prefix: []string{"observe"}, Loop: []string{"observe", "toggle", "deliver", "observe", "toggle"}}
	f := fairness{weak: bit(1), strong: bit(0) | bit(2)}
	w, err := replay(context.Background(), m, a, f, l)
	want := []Analysis{{"observe", "continuous", 2}, {"deliver", "intermittent", 0}, {"absent", "never", 0}}
	if err != nil || w == nil || w.Kind != "LIVELOCK" || !slices.Equal(w.Analysis, want) {
		t.Fatalf("weakly fair loop = %+v, %v; want %+v", w, err, want)
	}
	if w, err := replay(context.Background(), m, a, fairness{strong: bit(1)}, l); err != nil || w != nil {
		t.Fatalf("a miss cannot satisfy strong fairness: %+v, %v", w, err)
	}
	l.Loop = []string{"toggle", "toggle"}
	if w, err := replay(context.Background(), m, a, fairness{weak: bit(0)}, l); err != nil || w != nil {
		t.Fatalf("prefix occurrence cannot satisfy weak fairness: %+v, %v", w, err)
	}
}

func TestReplayTerminalEvidence(t *testing.T) {
	m := Model[int]{
		Names:   []string{"miss"},
		Step:    func(s, e int) int { return s },
		Trigger: func(s int) bool { return true },
		Goal:    func(s int) bool { return false },
		Allowed: func(s, e int) bool { return false },
		Taken:   func(s, e, next int) bool { return false },
	}
	a := actions{names: m.Names, bits: []uint64{bit(0)}}
	l := Lasso{Loop: []string{Terminal, Terminal}}
	w, err := replay(context.Background(), m, a, fairness{strong: bit(0)}, l)
	if err != nil || w == nil || w.Kind != "DEADLOCK" || !slices.Equal(w.Analysis, []Analysis{{"miss", "never", 0}}) {
		t.Fatalf("terminal replay = %+v, %v", w, err)
	}
	for _, bad := range []Lasso{
		{},
		{PendingFrom: -1, Loop: l.Loop},
		{PendingFrom: 1, Loop: l.Loop},
		{Prefix: []string{Terminal}, Loop: l.Loop},
		{Loop: []string{Terminal, "miss"}},
		{Loop: []string{"miss", Terminal}},
		{Prefix: []string{"miss", "unknown"}, Loop: l.Loop},
		{Prefix: []string{"miss"}, Loop: []string{"unknown"}},
	} {
		if w, err := replay(context.Background(), m, a, fairness{}, bad); w != nil || !errors.Is(err, errInvalid) {
			t.Errorf("malformed %+v: got %+v, %v", bad, w, err)
		}
	}
	for _, changed := range []Lasso{{Prefix: []string{"miss"}, Loop: l.Loop}, {Loop: []string{"miss"}}} {
		if w, err := replay(context.Background(), m, a, fairness{}, changed); w != nil || err != nil {
			t.Errorf("now disallowed %+v: got %+v, %v", changed, w, err)
		}
	}
	m.Allowed = nil
	if w, err := replay(context.Background(), m, a, fairness{}, l); w != nil || !errors.Is(err, errInvalid) {
		t.Fatalf("allowed uncredited event is not a deadlock: %+v, %v", w, err)
	}
}

func TestReplayCanceledDuringLoop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := Model[int]{
		Names:   []string{"idle"},
		Trigger: func(s int) bool { return true },
		Goal:    func(s int) bool { return false },
		Step: func(s, e int) int {
			cancel()
			return s
		},
	}
	w, err := replay(ctx, m, actions{}, fairness{}, Lasso{Loop: m.Names})
	if w != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted replay = %+v, %v", w, err)
	}
}

func TestReplayExplicitEnabledOffWalk(t *testing.T) {
	m := Model[int]{
		Names:   []string{"advance", "wait", "other"},
		Step:    func(s, e int) int { return 1 },
		Trigger: func(s int) bool { return s == 0 },
		Goal:    func(s int) bool { return false },
	}
	l := Lasso{Prefix: []string{"advance"}, Loop: []string{"wait"}}
	for _, bad := range []int{0, 1} {
		m.Enabled = func(s, e int) bool { return s != bad || e != 2 }
		if w, err := replay(context.Background(), m, actions{}, fairness{}, l); w != nil || !errors.Is(err, errInvalid) {
			t.Errorf("inconsistent enabled at %d: got %+v, %v", bad, w, err)
		}
	}
}
