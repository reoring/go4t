package lab

import "testing"

func experimentF(t *testing.T) {
	var accepted, rejected []string
	accept := func(name string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("F %s: %v", name, err)
		}
		accepted = append(accepted, name)
	}
	reject := func(name string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("F accepted %s", name)
		}
		rejected = append(rejected, name)
	}

	// Advance reaches an unsafe two-cycle. Act is missing before the cycle
	// and an effectful self-loop within it. Only the last two details agree.
	open := Label{Observation: "open", Safe: true}
	done := Label{Observation: "closed", Trigger: true, Goal: true, Enabled: 2}
	const result = "read,write/2"
	s := Source{
		Events: []string{"Advance", "Act"}, States: 5,
		Label: func(i int) Label {
			if i < 3 {
				return open
			}
			return done
		},
		Step: func(i, e int) Edge {
			if e == 0 {
				if i >= 4 {
					return Edge{To: 3}
				}
				return Edge{To: i + 1}
			}
			if i < 3 {
				return Edge{To: -1}
			}
			return Edge{To: i, Output: result, Taken: true}
		},
	}
	candidate := func() Partition {
		return Partition{Class: []int{0, 1, 2, 3, 3}, Q: Graph{
			Events: []string{"Advance", "Act"}, Labels: []Label{open, open, open, done},
			Edges: [][]Edge{
				{{To: 1}, {To: -1}},
				{{To: 2}, {To: -1}},
				{{To: 3}, {To: -1}},
				{{To: 3}, {To: 3, Output: result, Taken: true}},
			},
		}}
	}
	p := candidate()
	accept("unsafe-exact", checkExact(s, p))
	accept("delayed-separator", checkPairs(p.Q))
	identity := Partition{Class: []int{0, 1, 2, 3, 4}, Q: s.Graph()}
	accept("nonminimal-exact", checkExact(s, identity))
	reject("equivalent-cycle", checkPairs(identity.Q))

	for _, c := range []struct {
		name   string
		change func(*Partition)
	}{
		{"alphabet", func(p *Partition) { p.Q.Events[0], p.Q.Events[1] = p.Q.Events[1], p.Q.Events[0] }},
		{"initial", func(p *Partition) { p.Class[0] = 1 }},
		{"short-map", func(p *Partition) { p.Class = p.Class[:4] }},
		{"bad-class", func(p *Partition) { p.Class[4] = -1 }},
		{"false-merge", func(p *Partition) { p.Class[4] = 2 }},
		{"outside-image", func(p *Partition) {
			p.Q.Labels = append(p.Q.Labels, open)
			p.Q.Edges = append(p.Q.Edges, p.Q.Edges[0])
		}},
		{"missing-row", func(p *Partition) { p.Q.Edges = p.Q.Edges[:3] }},
		{"missing-slot", func(p *Partition) { p.Q.Edges[2] = p.Q.Edges[2][:1] }},
		{"observation", func(p *Partition) { p.Q.Labels[0].Observation = "closed" }},
		{"false-safety", func(p *Partition) { p.Q.Labels[3].Safe = true }},
		{"trigger", func(p *Partition) { p.Q.Labels[3].Trigger = false }},
		{"goal", func(p *Partition) { p.Q.Labels[3].Goal = false }},
		{"enabled", func(p *Partition) { p.Q.Labels[3].Enabled = 0 }},
		{"invented-loop", func(p *Partition) { p.Q.Edges[0][1] = Edge{To: 0} }},
		{"dropped-loop", func(p *Partition) { p.Q.Edges[3][0] = Edge{To: -1} }},
		{"disabled-output", func(p *Partition) { p.Q.Edges[1][1].Output = result }},
		{"redirect", func(p *Partition) { p.Q.Edges[0][0].To = 2 }},
		{"order", func(p *Partition) { p.Q.Edges[3][1].Output = "write,read/2" }},
		{"cost", func(p *Partition) { p.Q.Edges[3][1].Output = "read,write/1" }},
		{"taken", func(p *Partition) { p.Q.Edges[3][1].Taken = false }},
	} {
		bad := candidate()
		c.change(&bad)
		reject("exact/"+c.name, checkExact(s, bad))
	}
	larger, extra := s, candidate()
	larger.States++
	extra.Class = append(extra.Class, 3)
	reject("unreachable-detail", checkExact(larger, extra))
	changed := s
	changed.Step = func(i, e int) Edge {
		x := s.Step(i, e)
		if i == 4 && e == 1 {
			x.Taken = false
		}
		return x
	}
	reject("nonrepresentative-source-change", checkExact(changed, p))
	changed.Step = func(int, int) Edge { return Edge{To: s.States} }
	reject("source-range", checkExact(changed, p))

	// Isolate the immediate seeds: no distinguishing suffix is available
	// after an allowed step since both destinations are the same state.
	pair := func(name string, label Label, x, y Edge, test Predicate) {
		t.Helper()
		g := Graph{Events: []string{"Step"}, Labels: []Label{{}, label}, Edges: [][]Edge{{x}, {y}}}
		accept("pairs/"+name, checkPairs(g))
		accept("basis/"+name, checkBasis(g, []Predicate{test}))
	}
	step := Edge{To: 1}
	for _, c := range []struct {
		name  string
		label Label
	}{
		{"observation", Label{Observation: "other"}}, {"safety", Label{Safe: true}},
		{"trigger", Label{Trigger: true}}, {"goal", Label{Goal: true}}, {"enabled", Label{Enabled: 1}},
	} {
		pair(c.name, c.label, step, step, Predicate{Kind: StateIs})
	}
	pair("allowed", Label{}, step, Edge{To: -1}, Predicate{Kind: Allowed})
	pair("taken", Label{}, step, Edge{To: 1, Taken: true}, Predicate{Kind: OutputIs, Taken: true})
	pair("order", Label{}, Edge{To: 1, Output: result}, Edge{To: 1, Output: "write,read/2"}, Predicate{Kind: OutputIs, Output: result})

	chain := func(root Predicate) []Predicate {
		return []Predicate{root, {Kind: Pre, Child: 0}, {Kind: Pre, Child: 1}}
	}
	tests := chain(Predicate{Kind: StateIs, Label: done})
	accept("pre-state", checkBasis(p.Q, tests))
	accept("pre-allowed", checkBasis(p.Q, chain(Predicate{Kind: Allowed, Event: 1})))
	accept("pre-output", checkBasis(p.Q, chain(Predicate{Kind: OutputIs, Event: 1, Output: result, Taken: true})))
	terminal := candidate().Q
	terminal.Edges[3][0] = Edge{To: -1}
	accept("guarded-pre", checkBasis(terminal, tests))
	reject("equivalent-vectors", checkBasis(identity.Q, tests))
	reject("missing-separator", checkBasis(p.Q, tests[:2]))
	reject("disabled-as-empty", checkBasis(p.Q, chain(Predicate{Kind: OutputIs, Event: 1})))
	reject("false-credit", checkBasis(p.Q, chain(Predicate{Kind: OutputIs, Event: 1, Output: result})))
	reject("false-result", checkBasis(p.Q, chain(Predicate{Kind: OutputIs, Event: 1, Output: "write,read/2", Taken: true})))
	bad := candidate()
	bad.Q.Edges[3][0].To = len(bad.Q.Labels)
	reject("exact/range", checkExact(s, bad))
	reject("pairs/range", checkPairs(bad.Q))
	reject("basis/range", checkBasis(bad.Q, tests))

	// Even a separating prefix cannot certify an ill-formed suffix.
	for _, c := range []struct {
		name string
		bad  Predicate
	}{
		{"unknown-kind", Predicate{Kind: -1}},
		{"event-range", Predicate{Kind: Allowed, Event: 2}},
		{"negative-event", Predicate{Kind: OutputIs, Event: -1}},
		{"stray-child", Predicate{Kind: StateIs, Child: 1}},
		{"negative-child", Predicate{Kind: Pre, Child: -1}},
		{"cycle", Predicate{Kind: Pre, Child: 3}},
		{"forward", Predicate{Kind: Pre, Child: 4}},
	} {
		reject("dag/"+c.name, checkBasis(p.Q, append(tests, c.bad, Predicate{Kind: Allowed})))
	}
	t.Logf("F %d details x %d slots -> %d classes; %d accepted %v; %d rejected %v", s.States, len(s.Events), len(p.Q.Labels), len(accepted), accepted, len(rejected), rejected)
}
