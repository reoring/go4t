package population

import (
	"math"
	"slices"
	"strings"
	"testing"
)

func roleModel() Model {
	return Model{
		SharedCount: 2, WorkerCount: 2, Events: []string{"Wait", "Change"},
		Global: func(int) bool { return true },
		Local:  func(int, int) bool { return true },
		Effect: func(int, int, int) bool { return true },
		Step: func(g, a, e int) (int, int) {
			if e == 1 && a == 0 {
				return 1, 1
			}
			return g, a
		},
	}
}

func TestSelectRoleFailures(t *testing.T) {
	for _, tc := range []struct {
		role string
		set  func(*Model)
	}{
		{"initial pair", func(m *Model) { m.Pair = func(_, a, b int) bool { return a != b } }},
		{"shared", func(m *Model) { m.Global = func(g int) bool { return g == 0 } }},
		{"own", func(m *Model) { m.Local = func(_, a int) bool { return a == 0 } }},
		{"foreign", func(m *Model) { m.Local = func(g, a int) bool { return g == 0 || a == 1 } }},
		{"left", func(m *Model) { m.Pair = func(_, a, b int) bool { return a == 0 || b == 1 } }},
		{"right", func(m *Model) { m.Pair = func(_, a, b int) bool { return a == 1 || b == 0 } }},
		// All three pre-state workers have ordinal zero at distinct positions.
		{"third", func(m *Model) { m.Pair = func(g, a, b int) bool { return g == 0 || a == 1 || b == 1 } }},
		{"effect", func(m *Model) { m.Effect = func(g, _, e int) bool { return e == 0 || g == 1 } }},
	} {
		m := roleModel()
		tc.set(&m)
		r := Select(m, nil, MaxPairs)
		if !strings.Contains(r.Problem, tc.role) || r.Bound != "" || len(r.Kept) != 0 {
			t.Errorf("missed %s violation: %+v", tc.role, r)
		}
	}
}

func TestSelectForeignCanRequirePairHelper(t *testing.T) {
	m := roleModel()
	m.Local = func(g, a int) bool { return a == 0 || g == 1 }
	m.Extra = []func(int, int, int) bool{func(_, a, b int) bool { return a == 0 || b == 0 }}
	pool := []Helper{{Function: "exclusive", Arity: 2}}
	for _, stale := range []bool{false, true} {
		m.Step = func(g, a, e int) (int, int) {
			if e == 0 && a == 0 && (stale || g == 0) {
				return 1, 1
			}
			if e == 1 && a == 1 {
				return 0, 0
			}
			return g, a
		}
		r := Select(m, pool, MaxPairs)
		if !stale && (r.Bound != "" || r.Problem != "" || !slices.Equal(r.Kept, []int{0})) {
			t.Fatalf("release lost the pair premise: %+v", r)
		}
		if stale && (r.Rounds != 2 || !strings.Contains(r.Problem, "foreign")) {
			t.Fatalf("failed exclusion still assumed by release: %+v", r)
		}
	}
}

func TestSelectMutualSupportAndPartialReduction(t *testing.T) {
	m := roleModel()
	m.Step = func(g, a, _ int) (int, int) { return a, g }
	m.Effect = func(_, a, _ int) bool { return a == 0 }
	m.Extra = []func(int, int, int) bool{
		func(g, _, _ int) bool { return g == 0 },
		func(int, int, int) bool { return true },
		func(_, a, _ int) bool { return a == 0 },
	}
	pool := []Helper{{Function: "off"}, {Function: "redundant"}, {Function: "idle", Arity: 1}}
	// The effect first needs idle, and preserving idle needs off. Retain
	// declaration order, not the order in which the trial found blockers.
	if r := Select(m, pool, MaxPairs); r.Problem != "" || r.Bound != "" || !slices.Equal(r.Kept, []int{0, 2}) {
		t.Fatalf("lost mutually supporting helpers: %+v", r)
	}
	// Eight actor/event valuations plus four foreign valuations close the
	// original conjunction. One more visit cannot close the empty trial.
	if r := Select(m, pool, 13); r.Bound != "" || r.Problem != "" || !slices.Equal(r.Kept, []int{0, 1, 2}) {
		t.Fatalf("partial reduction replaced the fixed point: %+v", r)
	}
}

func TestSelectWeakensOnlyBetweenRounds(t *testing.T) {
	m := roleModel()
	m.SharedCount, m.WorkerCount, m.Events = 4, 1, []string{"Tick"}
	m.Global = func(g int) bool { return g < 3 }
	m.Step = func(g, a, _ int) (int, int) { return g + 1, a }
	m.Extra = []func(int, int, int) bool{
		func(g, _, _ int) bool { return g != 0 },
		func(g, _, _ int) bool { return g != 1 },
		func(g, _, _ int) bool { return g != 2 },
	}
	pool := []Helper{{Function: "notInitial"}, {Function: "notOne"}, {Function: "notTwo"}}
	if r := Select(m, pool, 6); r.Bound == "" || r.Pairs != 6 || r.Rounds != 2 || r.Problem != "" {
		t.Fatalf("reset budget between rounds: %+v", r)
	}
	if r := Select(m, pool, MaxPairs); r.Rounds != 3 || !strings.Contains(r.Problem, "shared") {
		t.Fatalf("did not drop initially false and then refuted schemas: %+v", r)
	}
}

func TestSelectBoundsDisconnectedDomains(t *testing.T) {
	m := roleModel()
	m.WorkerCount = 50
	if r := Select(m, nil, 11_000); r.Bound != "" || r.Problem != "" {
		t.Fatalf("unneeded third-party product exhausted the budget: %+v", r)
	}
	m.SharedCount, m.WorkerCount = math.MaxInt, 1
	m.Step = func(g, a, _ int) (int, int) { return g, a }
	m.Global = func(g int) bool { return g == 0 }
	if r := Select(m, nil, 64); r.Bound == "" || r.Pairs != 64 || r.Problem != "" {
		t.Fatalf("unreachable ordinals bypassed the budget: %+v", r)
	}
	if r := Select(m, make([]Helper, MaxCandidates+1), 64); r.Bound == "" || r.Pairs != 0 {
		t.Fatalf("oversized pool entered selection: %+v", r)
	}
}
