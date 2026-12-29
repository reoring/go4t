package population

import (
	"errors"
	"strconv"
	"testing"

	engine "github.com/reoring/go4t/verify/population"
)

func discover(t *testing.T, s Model, m engine.Model, size int) engine.Helper {
	t.Helper()
	candidates, err := pool(&System{Model: s}, true)
	if err != nil || len(candidates) != size {
		t.Fatalf("expected %d candidates, got %d: %v", size, len(candidates), err)
	}
	m.SharedCount, m.WorkerCount, m.Events = s.Shared.Count(), s.Worker.Count(), s.Events
	m.Effect = func(int, int, int) bool { return true }
	r := engine.Select(m, candidates, engine.MaxPairs)
	if r.Bound != "" || r.Problem != "" || len(r.Kept) != 1 {
		t.Fatalf("expected a single strengthening: %+v", r)
	}
	return candidates[r.Kept[0]]
}

func TestPoolDeliveryAndNamedPrecedence(t *testing.T) {
	s := Model{
		Shared: Domain{Kind: "enum", Variants: []string{"Unshared"}},
		Worker: Domain{Kind: "record", Fields: []string{"closed", "pending", "invalidated", "visible"}},
		Events: []string{"Send", "Fence", "Arrive", "Reopen"},
	}
	const (
		closed = 1 << iota
		pending
		invalidated
		visible
	)
	m := engine.Model{
		Global: func(int) bool { return true },
		Local:  func(_, a int) bool { return a&closed == 0 || a&visible == 0 },
		Step: func(g, a, e int) (int, int) {
			switch {
			case e == 0 && a&closed == 0:
				a = a&^invalidated | pending
			case e == 1:
				a = a&^(invalidated|visible) | closed
				if a&pending != 0 {
					a |= invalidated
				}
			case e == 2 && a&pending != 0:
				if a&invalidated == 0 {
					a |= visible
				} else {
					a &^= visible
				}
				a &^= pending | invalidated
			case e == 3 && a&pending == 0:
				a &^= closed
			}
			return g, a
		},
	}
	if h := discover(t, s, m, 24); h.ID != "a.closed && a.pending => a.invalidated" || h.Arity != 1 {
		t.Fatalf("wrong receiver helper: %+v", h)
	}
	s.Extra = []Predicate{{Name: "never"}, {Name: "fenced", Arity: 1}}
	m.Extra = []func(int, int, int) bool{
		func(int, int, int) bool { return false },
		func(_, a, _ int) bool { return a&closed == 0 || a&pending == 0 || a&invalidated != 0 },
	}
	if h := discover(t, s, m, 26); h.ID != "fenced" || h.Function != "fenced" || h.Arity != 1 {
		t.Fatalf("named helper lost precedence over equivalent template: %+v", h)
	}
}

func TestPoolWriterOneHot(t *testing.T) {
	s := Model{
		Shared: Domain{Kind: "bool"},
		Worker: Domain{Kind: "enum", Variants: []string{"Idle", "Writer", "Retired"}},
		Events: []string{"Acquire", "Release", "RetryRelease"},
	}
	m := engine.Model{
		Global: func(int) bool { return true },
		Local:  func(int, int) bool { return true },
		Pair:   func(_, a, b int) bool { return a != 1 || b != 1 },
		Step: func(g, a, e int) (int, int) {
			if e == 0 && a == 0 && g == 0 {
				return 1, 1
			}
			if e == 1 && a == 1 {
				return 0, 2
			}
			return g, a
		},
	}
	if h := discover(t, s, m, 27); h.ID != "a.Writer => g" || h.Arity != 1 || !h.If[0].Enum {
		t.Fatalf("wrong writer helper: %+v", h)
	}
}

func TestPoolThirdPartyStrengthening(t *testing.T) {
	s := Model{
		Shared: Domain{Kind: "record", Fields: []string{"sealed", "started", "multiple"}},
		Worker: Domain{Kind: "bool"},
		Events: []string{"Activate", "Seal"},
	}
	const sealed, started, multiple = 1, 2, 4
	m := engine.Model{
		Global: func(g int) bool { return g&multiple == 0 || g&started != 0 },
		Local:  func(g, a int) bool { return a == 0 || g&started != 0 },
		Pair:   func(g, a, b int) bool { return g&sealed == 0 || a == 0 || b == 0 },
		Step: func(g, a, e int) (int, int) {
			if e == 0 && a == 0 && g&sealed == 0 {
				if g&started != 0 {
					g |= multiple
				}
				return g | started, 1
			}
			if e == 1 && a == 0 && g&multiple == 0 {
				return g | sealed, 0
			}
			return g, a
		},
	}
	if h := discover(t, s, m, 27); h.ID != "a && b => g.multiple" || h.Arity != 2 {
		t.Fatalf("wrong third-party premise: %+v", h)
	}
}

func TestPoolAggregateCap(t *testing.T) {
	// Eight facts give 224 single-position schemas plus 16 pair schemas.
	d := Domain{Kind: "record", Fields: []string{"red", "blue", "black", "white"}}
	s := &System{Model: Model{Shared: d, Worker: d}}
	for i := range 16 {
		s.Extra = append(s.Extra, Predicate{Name: "hint" + strconv.Itoa(i)})
	}
	got, err := pool(s, true)
	if err != nil || len(got) != engine.MaxCandidates || got[len(got)-1].ID != "a.white && b.white => g.white" {
		t.Fatalf("exact cap truncated or rejected: %d, %v", len(got), err)
	}
	s.Extra = append(s.Extra, Predicate{Name: "overflow"})
	if got, err := pool(s, true); !errors.Is(err, ErrBound) || got != nil {
		t.Fatalf("partial automatic pool: %d, %v", len(got), err)
	}
	s.Worker = Domain{Kind: "enum", Variants: make([]string, 1<<16)}
	if got, err := pool(s, true); !errors.Is(err, ErrBound) || got != nil {
		t.Fatalf("oversized vocabulary: %d, %v", len(got), err)
	}
	if got, err := pool(s, false); err != nil || len(got) != len(s.Extra) || got[16].Function != "overflow" {
		t.Fatalf("disabled templates still charged: %d, %v", len(got), err)
	}
}
