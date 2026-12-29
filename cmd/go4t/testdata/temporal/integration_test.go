package temporal

import (
	"fmt"
	"math/bits"
	"slices"
	"testing"
)

// Only an eligible full graph can enter synthesis. Check fair continuation
// from every reachable component independently of the response restriction.
func progressOracle(t *testing.T, g graph, candidates uint64) oracle {
	t.Helper()
	if err := prepare(g); err != nil {
		t.Fatal(err)
	}
	p := pendingPaths(g)
	if !p.Trigger {
		return nil
	}
	if !fairContinuation(g, p, fairness{Strong: candidates}) {
		t.Fatal("reachable state without a fair continuation at maximum strength")
	}
	return func(f fairness) *lasso {
		t.Helper()
		if f.Weak&f.Strong != 0 || (f.Weak|f.Strong)&^candidates != 0 {
			t.Fatalf("invalid fairness vector %+v", f)
		}
		at, loop, ok := fairCycle(g, p.Pending, f)
		if !ok {
			return nil
		}
		if at < 0 || at >= len(g) || !p.Pending[at] {
			t.Fatalf("loop outside pending suffix at %d", at)
		}
		l := p.witness(at, loop)
		if err := replay(g, f, *l); err != nil {
			t.Fatalf("unreproducible %+v under %+v: %v", *l, f, err)
		}
		return l
	}
}

// Cover the reverse basin of each fair loop. If a vertex outside that basin
// reaches a fair walk, it has to stay in the remaining subgraph.
func fairContinuation(g graph, p paths, f fairness) bool {
	keep := make([]bool, len(g))
	reverse := make([][]int, len(g))
	left := 0
	for i, n := range g {
		if p.parent[i] == -2 {
			continue
		}
		keep[i] = true
		left++
		for _, e := range n.Edges {
			reverse[e.To] = append(reverse[e.To], i)
		}
	}
	for left > 0 {
		at, loop, ok := fairCycle(g, keep, f)
		if !ok || !keep[at] || len(loop) == 0 {
			return false
		}
		queue := []int{at}
		keep[at] = false
		for head := 0; head < len(queue); head++ {
			for _, v := range reverse[queue[head]] {
				if keep[v] {
					keep[v] = false
					queue = append(queue, v)
				}
			}
		}
		left -= len(queue)
	}
	return true
}

func vectors(n int) []fairness {
	all := []fairness{{}}
	for i := range n {
		for _, f := range all {
			all = append(all, fairness{Weak: f.Weak | bit(i), Strong: f.Strong}, fairness{Weak: f.Weak, Strong: f.Strong | bit(i)})
		}
	}
	return all
}

func atLeast(f, min fairness) bool {
	return f.Strong&min.Strong == min.Strong && (f.Weak|f.Strong)&min.Weak == min.Weak
}

func verifySolution(t *testing.T, g graph, check oracle, candidates uint64, concrete func(lasso) error) solution {
	t.Helper()
	calls := 0
	s := synthesize(g, candidates, func(f fairness) *lasso { calls++; return check(f) })
	if s.Queries != calls {
		t.Fatalf("synthesis work: %d vs %d calls", s.Queries, calls)
	}
	verify := func(f fairness, l lasso) {
		t.Helper()
		if err := replay(g, f, l); err != nil {
			t.Fatal(err)
		}
		if concrete != nil {
			if err := concrete(l); err != nil {
				t.Fatal(err)
			}
		}
	}
	if s.Impossible != nil {
		verify(fairness{Strong: candidates}, *s.Impossible)
		return s
	}
	if check(s.Fair) != nil || len(s.Weakened) != bits.OnesCount64(s.Fair.Weak|s.Fair.Strong) {
		t.Fatalf("insufficient/uncertified solution %+v", s)
	}
	for i, l := range s.Weakened {
		w := s.Fair
		if w.Strong&bit(i) != 0 {
			w.Strong &^= bit(i)
			w.Weak |= bit(i)
		} else if w.Weak&bit(i) != 0 {
			w.Weak &^= bit(i)
		} else {
			t.Fatalf("irrelevant weakening %d", i)
		}
		verify(w, l)
		if replay(g, s.Fair, l) == nil {
			t.Fatalf("weakening %d also violates original", i)
		}
	}
	return s
}

func TestTemporalFinalizer(t *testing.T) {
	const actions = 0b1111 // Observe, Submit, DeliverClose, FinishClose
	for _, mutant := range []bool{false, true} {
		g, concrete := finalizerGraph(t, mutant)
		check := progressOracle(t, g, actions)
		if check == nil {
			t.Fatal("never deletes")
		}
		unconditional := unfairResponse(g)
		if unconditional == nil || check(fairness{}) == nil {
			t.Fatal("expected a non-progress trace without scheduling guarantees")
		}
		if err := replay(g, fairness{}, *unconditional); err != nil {
			t.Fatal(err)
		}
		if err := concrete(*unconditional); err != nil {
			t.Fatal(err)
		}
		cycle := lasso{Prefix: []string{"Observe", "Submit", "Delete", "Observe"}, PendingFrom: 3, Loop: []string{"Restart", "Observe"}}
		if err := concrete(cycle); err != nil {
			t.Fatal(err)
		}
		if err := replay(g, fairness{Weak: actions}, cycle); err != nil {
			t.Fatalf("WF cannot exclude intermittent submit: %v", err)
		}
		if replay(g, fairness{Strong: bit(1)}, cycle) == nil {
			t.Fatal("SF did not exclude intermittent submit")
		}
		s := verifySolution(t, g, check, actions, concrete)
		// Independently enumerate every strength assignment. Keep all the
		// minimal points rather than assuming the synthesizer found the only one.
		var good, minimal []fairness
		for _, f := range vectors(4) {
			if check(f) == nil {
				good = append(good, f)
			}
		}
		for _, f := range good {
			if !slices.ContainsFunc(good, func(other fairness) bool { return f != other && atLeast(f, other) }) {
				minimal = append(minimal, f)
			}
		}
		t.Logf("mutant=%t states=%d sufficient=%d/81 minimal=%+v synthesis queries=%d", mutant, len(g), len(good), minimal, s.Queries)
		if mutant {
			if len(good) != 0 || s.Impossible == nil {
				t.Fatal("lost close must survive all assumptions")
			}
			t.Logf("mutant survives all SF: %+v", *s.Impossible)
			continue
		}
		if s.Impossible != nil || !slices.Contains(minimal, s.Fair) {
			t.Fatal("synthesis disagrees with complete enumeration")
		}
		if s.Fair != (fairness{Weak: bit(0) | bit(2) | bit(3), Strong: bit(1)}) || len(minimal) != 1 || len(good) != 8 {
			t.Fatalf("revisit cleanup scheduling hypothesis: %+v", minimal)
		}
		for i, name := range []string{"Observe", "Submit", "DeliverClose", "FinishClose"} {
			if l, ok := s.Weakened[i]; ok {
				t.Logf("weaken %s: prefix=%v pending_from=%d loop=%v", name, l.Prefix, l.PendingFrom, l.Loop)
			}
		}
	}
}

// A consumed observation cannot authorize a second effect. Repeated loss of
// fresh evidence is safe but can prevent disposal. This synthetic model is
// not an assertion about a specific provider or implementation.
func TestTemporalReobserve(t *testing.T) {
	const observe, detach, remove = 0, 1, 2
	for _, persistent := range []bool{false, true} {
		g := graph{
			{Trigger: true, Enabled: bit(observe), Edges: []edge{{"Observe", 1, bit(observe)}, {"ReadFailed", 0, 0}}},
			{Enabled: bit(detach), Edges: []edge{{"Detach", 2, bit(detach)}, {"Expire", 0, 0}}},
			{Enabled: bit(observe), Edges: []edge{{"Reobserve", 3, bit(observe)}, {"ReadFailed", 2, 0}}},
			{Enabled: bit(remove), Edges: []edge{{"Remove", 4, bit(remove)}, {"Expire", 2, 0}}},
			{Goal: true},
		}
		if persistent {
			g[1].Edges[1].To = 1
			g[3].Edges[1].To = 3
			g[1].Edges[1].Event = "Retry"
			g[3].Edges[1].Event = "Retry"
		}
		check := progressOracle(t, g, 7)
		s := verifySolution(t, g, check, 7, nil)
		want := fairness{Weak: bit(observe), Strong: bit(detach) | bit(remove)}
		if persistent {
			want = fairness{Weak: 7}
		}
		if s.Impossible != nil || s.Fair != want {
			t.Fatalf("unexpected assumptions %+v", s)
		}
		t.Logf("stable evidence=%v weak=%03b strong=%03b queries=%d", persistent, s.Fair.Weak, s.Fair.Strong, s.Queries)
	}
}

func TestTemporalVacuity(t *testing.T) {
	for _, goal := range []bool{true, false} {
		g := graph{{Goal: goal}, {Trigger: true}}
		if progressOracle(t, g, 0) != nil {
			t.Fatalf("unreachable trigger, initial goal=%v", goal)
		}
	}
	g := graph{{Trigger: true, Goal: true}}
	if check := progressOracle(t, g, 0); check == nil || check(fairness{}) != nil {
		t.Fatal("simultaneous fulfillment is not vacuity")
	}
}

// Brute-force walk summaries on a small graph. Search arbitrary paths up to
// a repeated (vertex, enabled intersection, enabled union, taken union), not
// just simple cycles. No SCC, fair pruning or predecessor table is shared.
func summaryCycle(g graph, f fairness) bool {
	type walk struct {
		at                 int
		every, some, taken uint64
	}
	for start, n := range g {
		if n.Goal {
			continue
		}
		q := []walk{{at: start, every: f.Weak}}
		seen := map[walk]bool{q[0]: true}
		for head := 0; head < len(q); head++ {
			w := q[head]
			from := g[w.at]
			for _, e := range from.Edges {
				if g[e.To].Goal {
					continue
				}
				next := walk{e.To, w.every & from.Enabled, w.some | from.Enabled, w.taken | e.Taken}
				if e.To == start && (next.every|(next.some&f.Strong))&^next.taken == 0 {
					return true
				}
				if !seen[next] {
					seen[next] = true
					q = append(q, next)
				}
			}
		}
	}
	return false
}

func TestTemporalExhaustiveFairWalks(t *testing.T) {
	// Two pending states, one goal. Each action may be absent, a no-op,
	// a transition to the other pending state, or an exit to the goal.
	count := 0
	for code := range 256 {
		g := graph{{Trigger: true, Edges: []edge{{"go", 1, 0}}}, {Trigger: true}, {Goal: true}}
		for i := range 2 {
			for a := range 2 {
				dst := (code >> (2 * (2*i + a))) & 3
				if dst != 0 {
					g[i].Enabled |= bit(a)
					g[i].Edges = append(g[i].Edges, edge{fmt.Sprint(a), dst - 1, bit(a)})
				}
			}
		}
		check := progressOracle(t, g, 3)
		s := verifySolution(t, g, check, 3, nil)
		possible := false
		for _, f := range vectors(2) {
			got := check(f) != nil
			if got != summaryCycle(g, f) {
				t.Fatalf("graph=%d fairness=%+v got witness=%v", code, f, got)
			}
			if !got {
				possible = true
				if f != s.Fair && atLeast(s.Fair, f) {
					t.Fatalf("graph %d: smaller sufficient vector %+v than %+v", code, f, s.Fair)
				}
			}
			if f == (fairness{}) && got != (unfairResponse(g) != nil) {
				t.Fatalf("inconsistent no-fairness verdict on %d", code)
			}
			count++
		}
		if possible != (s.Impossible == nil) {
			t.Fatalf("graph %d: wrong synthesis feasibility", code)
		}
	}
	t.Logf("%d fair-cycle decisions matched independent walk-summary exploration; 256 synthesis results checked", count)
}
