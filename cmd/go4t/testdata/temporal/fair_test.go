package temporal

import (
	"slices"
	"testing"
)

// fairCycle searches all of keep, independently of the initial state. Only
// internal edges earn credit, but even an edge leaving keep can enable an action.
func fairCycle(g graph, keep []bool, f fairness) (at int, loop []string, ok bool) {
	live := slices.Clone(keep)
	member := make([]bool, len(g))
	for {
		retry := false
		ok = streettComponents(g, live, func(scc []int) bool {
			for _, v := range scc {
				member[v] = true
			}
			always := f.Weak
			var sometimes, taken uint64
			cyclic := false
			for _, v := range scc {
				always &= g[v].Enabled
				sometimes |= f.Strong & g[v].Enabled
				for _, e := range g[v].Edges {
					if member[e.To] {
						cyclic = true
						taken |= e.Taken
					}
				}
			}

			// An unmet continuous obligation rules out every subcycle. For
			// an unmet strong obligation only its enabling states must go.
			viable := cyclic && always&^taken == 0
			missing := sometimes &^ taken
			if viable && missing == 0 {
				at, loop = streettWalk(g, scc, member, f.Weak, sometimes)
				return true
			}
			for _, v := range scc {
				member[v] = false
				live[v] = viable && g[v].Enabled&missing == 0
				retry = retry || live[v]
			}
			return false
		})
		if ok || !retry {
			return
		}
		// Each surviving component lost at least one vertex. Splitting it
		// can remove credits, so re-decompose before judging the remainder.
	}
}

// Tarjan in state and edge order. Inspect only popped components: pruning
// their vertices cannot affect low links in the rest of this pass.
func streettComponents(g graph, live []bool, inspect func([]int) bool) bool {
	type mark struct {
		index, low int
		stacked    bool
	}
	marks := make([]mark, len(g))
	var stack []int
	index := 0
	var visit func(int) bool
	visit = func(v int) bool {
		base := len(stack)
		stack = append(stack, v)
		index++
		m := &marks[v]
		*m = mark{index, index, true}
		for _, e := range g[v].Edges {
			if !live[e.To] {
				continue
			}
			n := &marks[e.To]
			if n.index == 0 {
				if visit(e.To) {
					return true
				}
				m.low = min(m.low, n.low)
			} else if n.stacked {
				m.low = min(m.low, n.index)
			}
		}
		if m.low != m.index {
			return false
		}
		scc := stack[base:]
		stack = stack[:base]
		for _, w := range scc {
			marks[w].stacked = false
		}
		return inspect(scc)
	}
	for v := range g {
		if live[v] && marks[v].index == 0 && visit(v) {
			return true
		}
	}
	return false
}

// Pick one internal edge per outstanding witness (or just one edge if none
// are required). Shortest connectors cannot add a new strong obligation:
// strong already includes every such action enabled anywhere in this SCC.
func streettWalk(g graph, scc []int, member []bool, weak, strong uint64) (at int, loop []string) {
	type predecessor struct {
		from  int
		event string
	}
	var parent []predecessor
	var queue []int
	here := -1
	connect := func(to int) {
		if here == to {
			return
		}
		if parent == nil {
			parent = make([]predecessor, len(g))
		} else {
			clear(parent)
		}
		queue = append(queue[:0], here)
		for i := 0; i < len(queue); i++ {
			v := queue[i]
			for _, e := range g[v].Edges {
				if !member[e.To] || e.To == here || parent[e.To].event != "" {
					continue
				}
				parent[e.To] = predecessor{v, e.Event}
				if e.To == to {
					base := len(loop)
					for to != here {
						loop = append(loop, parent[to].event)
						to = parent[to].from
					}
					slices.Reverse(loop[base:])
					return
				}
				queue = append(queue, e.To)
			}
		}
		panic("disconnected SCC")
	}

	need := weak | strong
	for _, v := range scc {
		for _, e := range g[v].Edges {
			if !member[e.To] {
				continue
			}
			// Either endpoint can witness a disabled weak action.
			covers := e.Taken | weak&^(g[v].Enabled&g[e.To].Enabled)
			if need != 0 && need&covers == 0 {
				continue
			}
			if here < 0 {
				at = v
			} else {
				connect(v)
			}
			loop = append(loop, e.Event)
			here = e.To
			need &^= covers
			if need == 0 {
				connect(at)
				return
			}
		}
	}
	panic("feasible SCC lacks witnesses")
}

func streettPrepared(t *testing.T, g graph) graph {
	t.Helper()
	if err := prepare(g); err != nil {
		t.Fatal(err)
	}
	return g
}

// Check only the returned walk, without borrowing credit from the SCC.
func streettCheck(t *testing.T, g graph, keep []bool, f fairness, want bool) {
	t.Helper()
	at, loop, ok := fairCycle(g, keep, f)
	t.Logf("WF=%#x SF=%#x: found=%t at=%d loop=%v", f.Weak, f.Strong, ok, at, loop)
	if ok != want {
		t.Fatalf("want found=%t", want)
	}
	if !ok {
		return
	}
	v := at
	var enabled, disabled, taken uint64
	for _, event := range loop {
		if !keep[v] {
			t.Fatalf("walk left keep at %d", v)
		}
		enabled |= g[v].Enabled
		disabled |= ^g[v].Enabled
		i := slices.IndexFunc(g[v].Edges, func(e edge) bool { return e.Event == event })
		if i < 0 {
			t.Fatalf("no event %q at %d", event, v)
		}
		e := g[v].Edges[i]
		taken |= e.Taken
		v = e.To
	}
	if len(loop) == 0 || v != at || f.Weak&^(disabled|taken) != 0 || f.Strong&enabled&^taken != 0 {
		t.Fatalf("invalid walk: end=%d enabled=%#x disabled=%#x taken=%#x", v, enabled, disabled, taken)
	}
}

func TestStreettIntermittent(t *testing.T) {
	x := bit(0)
	keep := []bool{true, true, false}
	for _, continuous := range []bool{false, true} {
		g := graph{
			{Enabled: x, Edges: []edge{{"tick", 1, 0}, {"finish", 2, x}}},
			{Edges: []edge{{"tick", 0, 0}}},
			{Goal: true},
		}
		if continuous {
			g[1].Enabled = x
			g[1].Edges = append(g[1].Edges, edge{"finish", 2, x})
		}
		streettPrepared(t, g)
		// Both tick edges change state but neither earns any credit.
		streettCheck(t, g, keep, fairness{Weak: x}, !continuous)
		streettCheck(t, g, keep, fairness{Strong: x}, false)
	}
}

func TestStreettProperSubcycle(t *testing.T) {
	x, y := bit(0), bit(1)
	g := streettPrepared(t, graph{
		{Enabled: x, Edges: []edge{{"B", 1, 0}, {"finish", 3, x}}},
		{Enabled: y, Edges: []edge{{"A", 0, y}, {"C", 2, 0}}},
		{Edges: []edge{{"B", 1, 0}}},
		{Goal: true},
	})
	keep := []bool{true, true, true, false}
	// Pruning A for x removes the only y credit. B-C survives WF(y),
	// but SF(y) also prunes B and leaves C without an internal edge.
	streettCheck(t, g, keep, fairness{Strong: x | y}, false)
	streettCheck(t, g, keep, fairness{Weak: y, Strong: x}, true)
}

func TestStreettCombinedWalk(t *testing.T) {
	x, y := bit(0), bit(1)
	keep := []bool{true, true, true, false}
	// Neither simple cycle suffices. The walk must return to the hub
	// between the two branches, whether visiting credits or disabled states.
	g := streettPrepared(t, graph{
		{Enabled: x | y, Edges: []edge{{"idle", 0, 0}, {"left", 1, x}, {"right", 2, y}}},
		{Enabled: x | y, Edges: []edge{{"back", 0, 0}, {"exit", 3, x | y}}},
		{Enabled: x | y, Edges: []edge{{"back", 0, 0}, {"exit", 3, x | y}}},
		{Goal: true},
	})
	streettCheck(t, g, keep, fairness{Weak: x, Strong: y}, true)
	g = streettPrepared(t, graph{
		{Enabled: x | y, Edges: []edge{{"idle", 0, 0}, {"left", 1, 0}, {"right", 2, 0}, {"exit", 3, x | y}}},
		{Enabled: y, Edges: []edge{{"back", 0, 0}, {"exit", 3, y}}},
		{Enabled: x, Edges: []edge{{"back", 0, 0}, {"exit", 3, x}}},
		{Goal: true},
	})
	streettCheck(t, g, keep, fairness{Weak: x | y}, true)
}

func TestStreettCreditedNoop(t *testing.T) {
	x, y := bit(0), bit(63)
	g := streettPrepared(t, graph{
		{}, // State 1 is unreachable from 0; keep alone selects this search.
		{Enabled: x | y, Edges: []edge{{"idle", 1, 0}, {"observe", 1, x | y}}},
	})
	streettCheck(t, g, []bool{false, true}, fairness{Weak: x, Strong: y | bit(2)}, true)
	streettCheck(t, g, []bool{true, false}, fairness{Strong: x | y}, true)
}

func TestStreettExactEnabled(t *testing.T) {
	for _, enabled := range []uint64{0, bit(2)} {
		g := graph{{Enabled: enabled, Edges: []edge{{"try", 0, enabled ^ bit(2)}}}}
		if err := prepare(g); err == nil {
			t.Fatalf("accepted inconsistent enabledness: %+v", g)
		} else {
			t.Log(err)
		}
	}
}

func TestStreettBottomContinuation(t *testing.T) {
	x, y := bit(0), bit(1)
	g := streettPrepared(t, graph{
		{Enabled: x, Edges: []edge{{"idle", 0, 0}, {"depart", 1, x}}},
		{Enabled: y, Edges: []edge{{"forward", 2, y}}},
		{Edges: []edge{{"back", 1, 0}}},
	})
	// The bottom pair supplies a fair continuation from every start.
	all := fairness{Strong: ^uint64(0)}
	streettCheck(t, g, []bool{true, true, true}, all, true)
	streettCheck(t, g, []bool{false, true, true}, all, true)
	streettCheck(t, g, []bool{true, false, false}, all, false)
	streettCheck(t, g, []bool{false, true, false}, fairness{}, false)
}
