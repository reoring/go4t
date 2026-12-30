package abstraction

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"

	c "github.com/reoring/go4t/verify/conformance"
)

func graphLoop[S comparable](initial S) Model[S] {
	return Model[S]{Initial: initial, Events: []string{"tick"},
		Step: func(s S, _ int) S { return s }, Label: func(S) StateLabel { return StateLabel{} }}
}

func TestGraphDiscoverySnapshotsAndFrontier(t *testing.T) {
	// BFS visits 2 before 1, and admits both a return and a loop at depth 2.
	next := [4][4]int{{2, -1, 1, 0}, {-1, -1, -1, -1}, {3, -1, 1, -1}, {0, -1, -1, 3}}
	fields, safety := c.Fields{}, []bool{false}
	marks := []c.Mark{{Kind: c.Read, Name: "Get"}, {Kind: c.Effect, Name: "Publish"}}
	var cost uint64
	m := Model[int]{
		Events:  []string{"Z", "Denied", "A", "Wait"},
		Allowed: func(s, e int) bool { return next[s][e] >= 0 },
		Step: func(s, e int) int {
			if next[s][e] < 0 {
				t.Fatal("ran a refused input")
			}
			return next[s][e]
		},
		Label: func(s int) StateLabel {
			fields["symbol"] = "level:" + strconv.Itoa(s)
			safety[0] = s != 1
			return StateLabel{Observation: fields, Safety: safety}
		},
		Output: func(s, e, dest int) TransitionOutput {
			if dest < 0 || next[s][e] != dest {
				t.Fatal("wrong transition passed to output")
			}
			marks[1].Value = strconv.Itoa(dest)
			cost = uint64(s + e)
			return TransitionOutput{Marks: marks, Cost: &cost}
		},
	}
	ctx := context.Background()
	for _, l := range []Limits{{Depth: 1}, {Depth: -1, States: 3}, {Depth: -1, Edges: 6}} {
		g, states, err := discover(ctx, m, Plan{}, l)
		if !errors.Is(err, ErrLimit) || states != nil || g.Rows != nil {
			t.Fatalf("%+v: leaked partial discovery: states=%v rows=%v err=%v", l, states, g.Rows, err)
		}
	}
	g, states, err := discover(ctx, m, Plan{}, Limits{Depth: 2, States: 4, Edges: 7})
	if err != nil || !slices.Equal(states, []int{0, 2, 1, 3}) || g.Transitions() != 7 {
		t.Fatalf("BFS states=%v edges=%d err=%v", states, g.Transitions(), err)
	}
	m.Events[0], fields["symbol"], safety[0], marks[1].Value, cost = "changed", "changed", false, "changed", 99
	if g.Events[0] != "Z" || len(g.Rows[2].Edges) != 0 {
		t.Fatalf("wrong alphabet or synthetic terminal: %+v", g)
	}
	for i, s := range states {
		r := g.Rows[i]
		if r.Label.Observation["symbol"] != "level:"+strconv.Itoa(s) || !slices.Equal(r.Label.Safety, []bool{s != 1}) || r.Label.Enabled != nil {
			t.Fatalf("wrong label at %d: %+v", i, r.Label)
		}
		for event, dest := range next[s] {
			e, ok := r.Edge(event)
			if ok != (dest >= 0) || ok && (states[e.To] != dest || e.Taken || e.Cost == nil || *e.Cost != uint64(s+event) ||
				!slices.Equal(e.Marks, []c.Mark{{Kind: c.Read, Name: "Get"}, {Kind: c.Effect, Name: "Publish", Value: strconv.Itoa(dest)}})) {
				t.Fatalf("%d/%d: wrong edge %+v (present %t)", i, event, e, ok)
			}
		}
	}
}

func TestGraphProgressEnabled(t *testing.T) {
	m := graphLoop(0)
	m.Events = []string{"Credit", "Denied", "Wait"}
	m.Allowed = func(_, e int) bool { return e != 1 }
	p := Plan{Progress: "response", Invariants: []string{"safe"}}
	var enabled []bool
	m.Label = func(int) StateLabel { return StateLabel{Safety: []bool{false}, Trigger: true, Enabled: enabled} }
	check := func(want []bool) {
		t.Helper()
		g, _, err := discover(context.Background(), m, p, Limits{})
		if err != nil || len(g.Rows) != 1 || !slices.Equal(g.Rows[0].Label.Enabled, want) || g.Transitions() != 2 {
			t.Fatalf("enabled=%v: graph=%+v err=%v", enabled, g, err)
		}
		for _, e := range g.Rows[0].Edges {
			if e.Taken != want[e.Event] || e.To != 0 {
				t.Fatalf("wrong loop credit: %+v", e)
			}
		}
	}
	check([]bool{true, false, true}) // nil Output credits all allowed loops
	m.Output = func(_, event, _ int) TransitionOutput { return TransitionOutput{Taken: event == 0} }
	check([]bool{true, false, false})
	enabled = []bool{true, false, false}
	check(enabled)
	for _, enabled = range [][]bool{{true}, {false, false, false}, {true, true, false}, {true, false, true}} {
		if g, _, err := discover(context.Background(), m, p, Limits{}); err == nil || g.Rows != nil {
			t.Fatalf("accepted inconsistent enabled bits %v: %+v", enabled, g)
		}
	}
}

func TestGraphRejectsInvalidInputs(t *testing.T) {
	for _, err := range []error{
		validModel(graphLoop((*int)(nil))),
		validModel(graphLoop([2]struct{ value float64 }{})),
		validModel(graphLoop[any]([]int{1})),
		validModel(graphLoop(struct{ key any }{})),
		validModel(graphLoop((chan int)(nil))),
	} {
		if err == nil {
			t.Fatal("accepted state without immutable, reflexive value identity")
		}
	}
	withoutStep, withoutLabel := graphLoop(0), graphLoop(0)
	withoutStep.Step, withoutLabel.Label = nil, nil
	for _, m := range []Model[int]{withoutStep, withoutLabel} {
		if _, _, err := discover(context.Background(), m, Plan{}, Limits{}); err == nil || errors.Is(err, ErrLimit) {
			t.Fatalf("missing required callback: %v", err)
		}
	}
	for _, l := range []Limits{{Depth: -2}, {States: -1}, {Edges: -1}} {
		if _, _, err := discover(context.Background(), graphLoop(0), Plan{}, l); err == nil || errors.Is(err, ErrLimit) {
			t.Fatalf("invalid budget %+v: %v", l, err)
		}
	}
	for _, names := range [][]string{nil, {" "}, {"a", "a"}, {"@terminal"}, {"\xff"}} {
		m := graphLoop(0)
		m.Events = names
		if validModel(m) == nil {
			t.Fatalf("accepted invalid alphabet %q", names)
		}
	}
	m := graphLoop(0)
	m.Step = func(s, _ int) int { return 1 - s }
	m.Label = func(s int) StateLabel { return StateLabel{Observation: c.Fields{strconv.Itoa(s): "same"}} }
	if g, _, err := discover(context.Background(), m, Plan{}, Limits{Depth: -1}); err == nil || g.Rows != nil {
		t.Fatalf("accepted changed observation keys: %+v", g)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m = graphLoop(0)
	m.Output = func(_, _, _ int) TransitionOutput { cancel(); return TransitionOutput{} }
	if g, states, err := discover(ctx, m, Plan{}, Limits{}); !errors.Is(err, context.Canceled) || g.Rows != nil || states != nil {
		t.Fatalf("canceled at last callback: graph=%+v states=%v err=%v", g, states, err)
	}
}

func TestGraphRowSchema(t *testing.T) {
	p := Plan{Invariants: []string{"safe"}, Fields: []Field{{Name: "ready"}, {Name: "phase", Values: []string{"New", "Old"}}},
		Effects: []string{"Get", "Set"}, Reads: []string{"Get"}, Cost: true}
	newRow := func() Row {
		cost := uint64(0)
		return Row{Label: StateLabel{Observation: c.Fields{"ready": "false", "phase": "Old"}, Safety: []bool{false}},
			Edges: []Edge{{Event: 1, TransitionOutput: TransitionOutput{Cost: &cost, Marks: []c.Mark{{Kind: c.Read, Name: "Get"}}}}}}
	}
	if err := validRow(newRow(), p, 2); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Row){
		"safety":    func(r *Row) { r.Label.Safety = nil },
		"enabled":   func(r *Row) { r.Label.Enabled = []bool{} },
		"bool":      func(r *Row) { r.Label.Observation["ready"] = "False" },
		"enum":      func(r *Row) { r.Label.Observation["phase"] = "Other" },
		"missing":   func(r *Row) { delete(r.Label.Observation, "ready") },
		"index":     func(r *Row) { r.Edges[0].Event = 2 },
		"order":     func(r *Row) { r.Edges = append(r.Edges, r.Edges[0]); r.Edges[1].Event = 0 },
		"duplicate": func(r *Row) { r.Edges = append(r.Edges, r.Edges[0]) },
		"cost":      func(r *Row) { r.Edges[0].Cost = nil },
		"read":      func(r *Row) { r.Edges[0].Marks[0].Kind = c.Effect },
		"unknown":   func(r *Row) { r.Edges[0].Marks[0].Name = "Other" },
		"encoding":  func(r *Row) { r.Edges[0].Marks[0].Stage = "\xff" },
	} {
		r := newRow()
		change(&r)
		if validRow(r, p, 2) == nil {
			t.Errorf("accepted invalid %s: %+v", name, r)
		}
	}
}
