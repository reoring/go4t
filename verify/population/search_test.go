package population

import (
	"math"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
)

func deliveryModel(broken bool) Model {
	const (
		closed = 1 << iota
		pending
		invalidated
		visible
	)
	return Model{
		SharedCount: 1, WorkerCount: 16,
		Events: []string{"Send", "Fence", "Arrive", "Reopen"},
		Step: func(g, a, e int) (int, int) {
			switch e {
			case 0:
				if a&closed == 0 {
					a = a&^invalidated | pending
				}
			case 1:
				a = closed | a&pending
				if !broken && a&pending != 0 {
					a |= invalidated
				}
			case 2:
				if a&pending != 0 {
					if a&invalidated == 0 {
						a |= visible
					}
					a &^= pending | invalidated
				}
			case 3:
				if a&pending == 0 {
					a &^= closed
				}
			}
			return g, a
		},
		Local: func(g, a int) bool { return a&closed == 0 || a&visible == 0 },
	}
}

func requireViolation(t *testing.T, r Result, failed string, path ...Action) {
	t.Helper()
	if r.Verdict != verify.Counterexample || r.Failed != failed || r.Trace == nil || *r.Trace == nil || !slices.Equal(*r.Trace, path) {
		t.Fatalf("want %s failure at %v, got %+v (trace %v)", failed, path, r, r.Trace)
	}
}

func TestExploreDeliveryOrbits(t *testing.T) {
	for _, symmetry := range []bool{false, true} {
		q := Search{Size: 3, Depth: -1, Symmetry: symmetry}
		want := uint64(216)
		if symmetry {
			want = 56
		}
		if r := Explore(deliveryModel(false), q); r.Verdict != verify.Exhaustive || r.Checked != want || r.Trace != nil {
			t.Fatalf("symmetry=%t: %+v", symmetry, r)
		}
		broken := Explore(deliveryModel(true), q)
		requireViolation(t, broken, "local", Action{0, "Send"}, Action{0, "Fence"}, Action{0, "Arrive"})
		q.Replay = broken.Trace
		if r := Explore(deliveryModel(false), q); r.Verdict != verify.Tested || r.Checked != 4 || r.Trace != nil {
			t.Fatalf("fixed replay: %+v", r)
		}
		// The actor moves to slot 2 after Send. Interpreting that slot as
		// an identity fences someone else and misses the violation.
		q.Replay = &[]Action{{0, "Send"}, {2, "Fence"}, {2, "Arrive"}}
		if r := Explore(deliveryModel(true), q); r.Verdict != verify.Tested || r.Checked != 3 {
			t.Fatalf("slot numbers treated as a witness: %+v", r)
		}
	}
}

func TestExplorePositionsAndSharedChanges(t *testing.T) {
	for _, symmetry := range []bool{false, true} {
		q := Search{Size: 1, Depth: -1, Symmetry: symmetry}
		m := Model{
			SharedCount: 2, WorkerCount: 2, Events: []string{"Activate", "Seal"},
			Step: func(g, a, e int) (int, int) {
				if g == 0 && a == 0 {
					return e, 1 - e
				}
				return g, a
			},
			Pair: func(g, a, b int) bool { return a != b },
		}
		if r := Explore(m, q); r.Verdict != verify.Exhaustive || r.Checked != 3 {
			t.Fatalf("singleton has no pair: %+v", r)
		}
		q.Size = 3
		requireViolation(t, Explore(m, q), "pair") // different positions, equal values
		for _, left := range []int{0, 1} {
			m.Pair = func(g, a, b int) bool { return a != left || a == b }
			requireViolation(t, Explore(m, q), "pair", Action{0, "Activate"})
		}
		m.Pair = func(g, a, b int) bool { return g == 0 || a == 0 || b == 0 }
		requireViolation(t, Explore(m, q), "pair", Action{0, "Activate"}, Action{1, "Activate"}, Action{2, "Seal"})
		m.Local = func(g, a int) bool { return g == 0 || a == 0 }
		requireViolation(t, Explore(m, q), "local", Action{0, "Activate"}, Action{1, "Seal"})
		m.Global = func(g int) bool { return g == 0 }
		requireViolation(t, Explore(m, q), "global", Action{0, "Seal"})
	}
}

func TestExploreReturningEffect(t *testing.T) {
	m := Model{
		SharedCount: 2, WorkerCount: 1, Events: []string{"Reset", "Set"},
		Step:   func(g, a, e int) (int, int) { return e, a },
		Effect: func(g, a, e int) bool { return g == 0 },
	}
	q := Search{Size: 3, Depth: -1, Symmetry: true, States: 2}
	r := Explore(m, q)
	requireViolation(t, r, "effect", Action{0, "Set"}, Action{0, "Reset"})
	if r.Checked != 2 {
		t.Fatalf("return to initial charged twice: %+v", r)
	}
	q.States, q.Depth = 1, 0
	q.Replay = &[]Action{{2, "Set"}, {1, "Reset"}, {0, "Set"}}
	r = Explore(m, q)
	requireViolation(t, r, "effect", Action{2, "Set"}, Action{1, "Reset"})
	if r.Checked != 2 {
		t.Fatalf("wrong replay count: %+v", r)
	}
	q.Depth, q.Replay = -1, nil
	m.Effect = func(g, a, e int) bool { return false }
	r = Explore(m, q)
	requireViolation(t, r, "effect", Action{0, "Reset"})
	if r.Checked != 1 {
		t.Fatalf("self-loop charged twice: %+v", r)
	}
}

func TestReplayValidatesSuffixBeforeInitial(t *testing.T) {
	m := deliveryModel(false)
	m.Global = func(int) bool {
		t.Fatal("called model on malformed replay")
		return false
	}
	for _, bad := range []Action{{-1, "Fence"}, {2, "Fence"}, {0, "Missing"}} {
		q := Search{Size: 2, Replay: &[]Action{{1, "Send"}, bad}}
		if r := Explore(m, q); r.Verdict != verify.Unsupported || r.Checked != 0 || r.Trace != nil {
			t.Fatalf("accepted suffix %v: %+v", bad, r)
		}
	}
	m.Events[1] = "Send"
	if r := Explore(m, Search{Size: 2, Replay: &[]Action{{0, "Send"}}}); r.Verdict != verify.Unsupported {
		t.Fatalf("ambiguous replay: %+v", r)
	}
}

func TestExploreLimitsAndLargeOrdinals(t *testing.T) {
	m := Model{
		SharedCount: math.MaxInt, WorkerCount: math.MaxInt, Events: []string{"Next"},
		InitialWorker: math.MaxInt - 257,
		Step: func(g, a, e int) (int, int) {
			if g == 0 {
				return 256, a
			}
			return g, math.MaxInt - 1
		},
	}
	for _, tc := range []struct {
		states, depth int
		verdict       verify.Verdict
		checked       uint64
	}{
		{0, 0, verify.Bounded, 1},
		{0, 1, verify.Bounded, 2},
		{2, -1, verify.Bounded, 2},
		{3, -1, verify.Bounded, 3},
		{4, -1, verify.Exhaustive, 4},
		{math.MaxInt, -1, verify.Exhaustive, 4},
	} {
		q := Search{Size: 2, Symmetry: true, States: tc.states, Depth: tc.depth}
		if r := Explore(m, q); r.Verdict != tc.verdict || r.Checked != tc.checked || r.Trace != nil {
			t.Fatalf("limits %+v: %+v", q, r)
		}
	}
	for _, size := range []int{-1, 0, MaxSize + 1, math.MaxInt} {
		if r := Explore(m, Search{Size: size}); r.Verdict != verify.Unsupported || r.Checked != 0 {
			t.Fatalf("accepted size %d: %+v", size, r)
		}
	}
	if r := Explore(m, Search{Size: MaxSize, Symmetry: true, States: 3, Depth: -1}); r.Verdict != verify.Bounded || r.Checked != 3 {
		t.Fatalf("maximum population: %+v", r)
	}
}

func TestExploreRequiresMatchingConcreteReplay(t *testing.T) {
	m := deliveryModel(false)
	m.Global = func(int) bool { return false }
	requireViolation(t, Explore(m, Search{Size: 2}), "global")
	// Violate the purity contract. The prefix and failed name still match,
	// but the replay reaches a different local value.
	m.Global = nil
	m.Local = func(g, a int) bool { return a == 0 }
	calls := 0
	m.Step = func(g, a, e int) (int, int) {
		calls++
		return g, calls
	}
	if r := Explore(m, Search{Size: 2, Symmetry: true, Depth: -1}); r.Verdict != verify.Unknown || r.Trace != nil || r.Failed != "" {
		t.Fatalf("published a non-reproducing witness: %+v", r)
	}
}
