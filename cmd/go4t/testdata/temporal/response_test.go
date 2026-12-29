package temporal

import (
	"fmt"
	"testing"
)

// Without fairness, any DFS back edge in the pending subgraph closes a
// violating walk. A nil witness alone says nothing about trigger reachability.
func unfairResponse(g graph) *lasso {
	p := pendingPaths(g)
	if !p.Trigger {
		return nil
	}
	// Zero is unseen, -1 is finished, positive is the path offset plus one.
	depth := make([]int, len(g))
	var path []string
	var visit func(int) *lasso
	visit = func(at int) *lasso {
		depth[at] = len(path) + 1
		for _, e := range g[at].Edges {
			if !p.Pending[e.To] || depth[e.To] < 0 {
				continue
			}
			path = append(path, e.Event)
			if d := depth[e.To]; d > 0 {
				return p.witness(e.To, path[d-1:])
			}
			if l := visit(e.To); l != nil {
				return l
			}
			path = path[:len(path)-1]
		}
		depth[at] = -1
		return nil
	}
	for i, pending := range p.Pending {
		if pending && depth[i] == 0 {
			if l := visit(i); l != nil {
				return l
			}
		}
	}
	return nil
}

// Replay only the supplied labels, from the concrete initial state. A prefix
// need not be the one chosen by search, and earns no fairness credit.
func replay(g graph, f fairness, l lasso) error {
	if l.PendingFrom < 0 || l.PendingFrom > len(l.Prefix) {
		return fmt.Errorf("invalid pending index %d", l.PendingFrom)
	}
	if len(l.Loop) == 0 {
		return fmt.Errorf("empty loop")
	}
	at := 0
	step := func(event string) (uint64, error) {
		for _, e := range g[at].Edges {
			if e.Event == event {
				at = e.To
				return e.Taken, nil
			}
		}
		return 0, fmt.Errorf("unknown event %q at state %d", event, at)
	}
	for i := range len(l.Prefix) + 1 {
		if i == l.PendingFrom && !g[at].Trigger {
			return fmt.Errorf("no trigger at prefix index %d", i)
		}
		if i >= l.PendingFrom && g[at].Goal {
			return fmt.Errorf("goal at prefix index %d", i)
		}
		if i == len(l.Prefix) {
			break
		}
		if _, err := step(l.Prefix[i]); err != nil {
			return err
		}
	}
	entry := at
	continuous := f.Weak
	var intermittent, taken uint64
	for i, event := range l.Loop {
		continuous &= g[at].Enabled
		intermittent |= f.Strong & g[at].Enabled
		credit, err := step(event)
		if err != nil {
			return err
		}
		if g[at].Goal {
			return fmt.Errorf("goal after loop event %d", i)
		}
		taken |= credit
	}
	if at != entry {
		return fmt.Errorf("loop ends at state %d, want %d", at, entry)
	}
	if missing := (continuous | intermittent) &^ taken; missing != 0 {
		return fmt.Errorf("unfair loop: missing actions %#x", missing)
	}
	return nil
}

// Independently explore the full pending-bit product, then peel sinks from
// its reachable pending states. A nonempty fixed point contains a cycle.
func respProduct(g graph) (trigger, cycle bool) {
	type state struct {
		at      int
		pending bool
	}
	enter := func(at int, pending bool) state {
		return state{at, (pending || g[at].Trigger) && !g[at].Goal}
	}
	initial := enter(0, false)
	live := map[state]bool{initial: true}
	queue := []state{initial}
	for head := 0; head < len(queue); head++ {
		s := queue[head]
		trigger = trigger || g[s.at].Trigger
		for _, e := range g[s.at].Edges {
			next := enter(e.To, s.pending)
			if !live[next] {
				live[next] = true
				queue = append(queue, next)
			}
		}
	}
	for s := range live {
		if !s.pending {
			delete(live, s)
		}
	}
	for {
		before := len(live)
	vertices:
		for s := range live {
			for _, e := range g[s.at].Edges {
				if live[enter(e.To, s.pending)] {
					continue vertices
				}
			}
			delete(live, s)
		}
		if len(live) == before {
			return trigger, before != 0
		}
	}
}

func TestResponseProduct(t *testing.T) {
	// Every simple directed graph on 1..3 vertices, including self-loops,
	// empty rows and unreachable vertices, with all P,Q assignments.
	labels := [...]string{"a", "b", "c"}
	var comparisons, ineligible, replayed int
	for n := 1; n <= len(labels); n++ {
		for edges := range bit(n * n) {
			g := make(graph, n)
			for i := range g {
				for j, event := range labels[:n] {
					if edges&bit(i*n+j) != 0 {
						g[i].Edges = append(g[i].Edges, edge{Event: event, To: j})
					}
				}
			}
			if err := prepare(g); err != nil {
				t.Fatal(err)
			}
			for props := range bit(2 * n) {
				for i := range g {
					g[i].Trigger = props&bit(i) != 0
					g[i].Goal = props&bit(n+i) != 0
				}
				trigger, cycle := respProduct(g)
				l := unfairResponse(g)
				if (l != nil) != cycle {
					t.Fatalf("%+v: product cycle=%t, witness=%+v", g, cycle, l)
				}
				comparisons++
				if !trigger {
					ineligible++
				} else if l != nil {
					if err := replay(g, fairness{}, *l); err != nil {
						t.Fatalf("%+v: replay %+v: %v", g, l, err)
					}
					replayed++
				}
			}
		}
	}
	t.Logf("%d differential comparisons; %d without reachable trigger; %d witnesses replayed", comparisons, ineligible, replayed)
}

func TestResponseBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name           string
		g              graph
		trigger, cycle bool
	}{
		{"real terminal", graph{{Trigger: true}}, true, true},
		{"only exit reaches Q", graph{{Trigger: true, Edges: []edge{{Event: "finish", To: 1}}}, {Goal: true}}, true, false},
		{"P and Q now", graph{{Trigger: true, Goal: true, Edges: []edge{{Event: "forget", To: 1}}}, {}}, true, false},
		{"fleeting P", graph{{Trigger: true, Edges: []edge{{Event: "lose", To: 1}}}, {Edges: []edge{{Event: "idle", To: 1}}}}, true, true},
		{"unreachable P", graph{{}, {Trigger: true}}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := prepare(tc.g); err != nil {
				t.Fatal(err)
			}
			trigger := pendingPaths(tc.g).Trigger
			l := unfairResponse(tc.g)
			if trigger != tc.trigger || (l != nil) != tc.cycle {
				t.Fatalf("trigger=%t, witness=%+v", trigger, l)
			}
			if l != nil {
				if err := replay(tc.g, fairness{}, *l); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestResponseReplay(t *testing.T) {
	a, b, c := bit(0), bit(63), bit(7)
	g := graph{
		{Trigger: true, Edges: []edge{{Event: "finish", To: 1}}},
		{Goal: true, Edges: []edge{{Event: "delay", To: 1}, {Event: "again", To: 2}}},
		{Trigger: true, Enabled: a | b, Edges: []edge{{Event: "lose", To: 3, Taken: a | b}}},
		{Enabled: a | b | c, Edges: []edge{
			{Event: "observe", To: 3, Taken: a | c}, {Event: "lose", To: 3},
			{Event: "switch", To: 4}, {Event: "finish", To: 1, Taken: b},
		}},
		{Enabled: a, Edges: []edge{{Event: "return", To: 3}, {Event: "observe", To: 4, Taken: a}}},
	}
	if err := prepare(g); err != nil {
		t.Fatal(err)
	}
	// Deliberately not the discovery prefix. Q discharges the first P, not
	// the second. "lose" takes two actions in the prefix and none at state 3.
	prefix := []string{"finish", "delay", "again", "lose"}
	for _, tc := range []struct {
		name string
		loop []string
		f    fairness
		ok   bool
	}{
		{"uncredited no-op", []string{"lose"}, fairness{}, true},
		{"credited no-op", []string{"observe"}, fairness{Strong: a}, true},
		{"late credit", []string{"lose", "observe"}, fairness{Weak: a, Strong: c}, true},
		{"prefix credit only", []string{"lose"}, fairness{Weak: a}, false},
		{"other action only", []string{"observe"}, fairness{Weak: a, Strong: b}, false},
		{"changed without credit", []string{"switch", "return"}, fairness{Weak: a}, false},
		{"intermittent WF", []string{"switch", "return"}, fairness{Weak: b}, true},
		{"intermittent SF", []string{"switch", "return"}, fairness{Strong: b}, false},
		{"never enabled", []string{"lose"}, fairness{Strong: bit(1)}, true},
		{"empty", nil, fairness{}, false},
		{"unknown suffix", []string{"lose", "again"}, fairness{}, false},
		{"open suffix", []string{"lose", "switch"}, fairness{}, false},
		{"invented stutter", []string{stutter}, fairness{}, false},
		{"goal in loop", []string{"finish", "again", "lose"}, fairness{}, false},
	} {
		l := lasso{Prefix: prefix, PendingFrom: 3, Loop: tc.loop}
		if err := replay(g, tc.f, l); (err == nil) != tc.ok {
			t.Errorf("%s: want valid=%t, got %v", tc.name, tc.ok, err)
		}
	}
	for _, i := range []int{-1, 0, 4, 5} {
		l := lasso{Prefix: prefix, PendingFrom: i, Loop: []string{"lose"}}
		if replay(g, fairness{}, l) == nil {
			t.Errorf("accepted invalid pending index %d", i)
		}
	}
	bad := lasso{Prefix: []string{"finish", "switch", "again", "lose"}, PendingFrom: 3, Loop: []string{"lose"}}
	if replay(g, fairness{}, bad) == nil {
		t.Error("accepted unknown prefix event")
	}
}
