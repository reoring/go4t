package abstraction

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
	c "github.com/reoring/go4t/verify/conformance"
	"github.com/reoring/go4t/verify/temporal"
)

// Advance reaches an unsafe two-cycle. Only its members admit Act, a credited
// effectful self-loop. The three preceding states need delayed distinctions.
func validationCycle() (Model[int], Artifact) {
	m := Model[int]{
		Events:  []string{"Advance", "Act"},
		Allowed: func(s, e int) bool { return e == 0 || s >= 3 },
		Step: func(s, e int) int {
			if e == 1 {
				if s < 3 {
					panic("stepped refused Act")
				}
				return s
			}
			if s == 4 {
				return 3
			}
			return s + 1
		},
		Label: func(s int) StateLabel {
			if s < 3 {
				return StateLabel{Observation: c.Fields{"phase": "Open"}, Safety: []bool{true}}
			}
			return StateLabel{Observation: c.Fields{"phase": "Closed"}, Safety: []bool{false}, Trigger: true, Goal: true}
		},
		Output: func(_, e, _ int) TransitionOutput {
			o := TransitionOutput{Cost: new(uint64)}
			if e == 1 {
				o.Marks = []c.Mark{{Kind: c.Read, Name: "Get"}, {Kind: c.Effect, Name: "Write"}}
				*o.Cost, o.Taken = 2, true
			}
			return o
		},
	}
	p := Plan{
		Invariants: []string{"safe"}, Progress: "done", Conformance: "ops",
		Fields: []Field{{Name: "phase", Values: []string{"Open", "Closed"}}},
		Reads:  []string{"Get"}, Effects: []string{"Get", "Write"}, Cost: true,
		Fairness:   temporal.Fairness{Weak: []string{"Advance"}, Strong: []string{"Act"}},
		Candidates: []string{"Act"}, Predicates: []string{"armed"},
		Explain: []ExplanationRequest{{Event: "Act", Attempt: "Get", Reject: "Write"}},
	}
	q := Graph{Events: slices.Clone(m.Events), Rows: make([]Row, 4)}
	for i := range q.Rows {
		r := &q.Rows[i]
		r.Label = m.Label(i)
		r.Label.Enabled = []bool{false, i == 3}
		r.Edges = []Edge{{Event: 0, To: min(i+1, 3), TransitionOutput: m.Output(i, 0, i+1)}}
	}
	q.Rows[3].Edges = append(q.Rows[3].Edges, Edge{Event: 1, To: 3, TransitionOutput: m.Output(3, 1, 3)})
	cert := Certificate{ClassOf: []int{0, 1, 2, 3, 3}, Tests: []Predicate{
		{Kind: "state", Label: &q.Rows[3].Label}, {Kind: "pre"}, {Kind: "pre", Child: 1},
	}}
	return m, Artifact{Plan: p, Quotient: q, Certificate: cert}
}

func TestValidateRejectsInexactArtifacts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Artifact)
	}{
		{"alphabet", func(a *Artifact) { slices.Reverse(a.Quotient.Events) }},
		{"initial", func(a *Artifact) { a.Certificate.ClassOf[0] = 1 }},
		{"short map", func(a *Artifact) { a.Certificate.ClassOf = a.Certificate.ClassOf[:4] }},
		{"unreachable detail", func(a *Artifact) { a.Certificate.ClassOf = append(a.Certificate.ClassOf, 3) }},
		{"invalid class", func(a *Artifact) { a.Certificate.ClassOf[4] = -1 }},
		{"false merge", func(a *Artifact) { a.Certificate.ClassOf[4] = 2 }},
		{"noncanonical bijection", func(a *Artifact) {
			a.Certificate.ClassOf[1], a.Certificate.ClassOf[2] = 2, 1
			r := a.Quotient.Rows
			r[1], r[2] = r[2], r[1]
			r[0].Edges[0].To, r[2].Edges[0].To = 2, 1
		}},
		{"outside image", func(a *Artifact) { a.Quotient.Rows = append(a.Quotient.Rows, a.Quotient.Rows[0]) }},
		{"missing row", func(a *Artifact) { a.Quotient.Rows = a.Quotient.Rows[:3] }},
		{"observation", func(a *Artifact) { a.Quotient.Rows[0].Label.Observation["phase"] = "Closed" }},
		{"invent violation", func(a *Artifact) { a.Quotient.Rows[0].Label.Safety[0] = false }},
		{"hide violation", func(a *Artifact) { a.Quotient.Rows[3].Label.Safety[0] = true }},
		{"trigger", func(a *Artifact) { a.Quotient.Rows[3].Label.Trigger = false }},
		{"goal", func(a *Artifact) { a.Quotient.Rows[3].Label.Goal = false }},
		{"enabled refusal", func(a *Artifact) { a.Quotient.Rows[0].Label.Enabled[1] = true }},
		{"invent silent loop", func(a *Artifact) {
			r := &a.Quotient.Rows[0]
			r.Edges = append(r.Edges, Edge{Event: 1, To: 0, TransitionOutput: TransitionOutput{Cost: new(uint64)}})
		}},
		{"drop loop", func(a *Artifact) { a.Quotient.Rows[3].Edges = a.Quotient.Rows[3].Edges[1:] }},
		{"redirect", func(a *Artifact) { a.Quotient.Rows[0].Edges[0].To = 2 }},
		{"outside range", func(a *Artifact) { a.Quotient.Rows[3].Edges[1].To = 4 }},
		{"event order", func(a *Artifact) { slices.Reverse(a.Quotient.Rows[3].Edges) }},
		{"duplicate event", func(a *Artifact) { a.Quotient.Rows[3].Edges[1].Event = 0 }},
		{"mark order", func(a *Artifact) { slices.Reverse(a.Quotient.Rows[3].Edges[1].Marks) }},
		{"mark value", func(a *Artifact) { a.Quotient.Rows[3].Edges[1].Marks[1].Value = "Other" }},
		{"lower cost", func(a *Artifact) { *a.Quotient.Rows[3].Edges[1].Cost = 1 }},
		{"absent vs zero", func(a *Artifact) { a.Plan.Cost = false; a.Quotient.Rows[0].Edges[0].Cost = nil }},
		{"credit and enabled", func(a *Artifact) {
			a.Quotient.Rows[3].Edges[1].Taken = false
			a.Quotient.Rows[3].Label.Enabled[1] = false
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, a := validationCycle()
			tc.change(&a)
			v := Validate(context.Background(), m, a, Limits{Depth: -1})
			if v.Exactness != verify.Unsupported || v.Minimality != "" || v.Checked != nil || v.Reason == "" {
				t.Fatalf("invalid correspondence: %+v", v)
			}
		})
	}
}

func TestValidateRechecksNonrepresentative(t *testing.T) {
	m, a := validationCycle()
	output := m.Output
	m.Output = func(s, e, next int) TransitionOutput {
		o := output(s, e, next)
		if s == 4 && e == 1 {
			o.Taken = false
		}
		return o
	}
	v := Validate(context.Background(), m, a, Limits{Depth: -1})
	if v.Exactness != verify.Unsupported || v.Checked != nil {
		t.Fatalf("accepted a stale merge: %+v", v)
	}
}

func TestValidateSeparatesExactnessFromMinimality(t *testing.T) {
	for _, change := range []string{"nonminimal", "insufficient tests", "cyclic suffix"} {
		m, a := validationCycle()
		switch change {
		case "nonminimal":
			// Identity preserves every edge, but the last two states agree forever.
			a.Certificate.ClassOf[4] = 4
			r := a.Quotient.Rows[3]
			r.Edges = slices.Clone(r.Edges)
			r.Edges[1].To = 4
			a.Quotient.Rows[3].Edges[0].To = 4
			a.Quotient.Rows = append(a.Quotient.Rows, r)
		case "insufficient tests":
			a.Certificate.Tests = a.Certificate.Tests[:2]
		case "cyclic suffix":
			a.Certificate.Tests = append(a.Certificate.Tests, Predicate{Kind: "pre", Child: 3})
		}
		v := Validate(context.Background(), m, a, Limits{Depth: -1})
		if v.Exactness != verify.Exhaustive || v.Minimality != verify.Unsupported || v.Checked != nil || v.Reason == "" {
			t.Fatalf("%s: %+v", change, v)
		}
	}
}

func TestValidateLimits(t *testing.T) {
	m, a := validationCycle()
	ctx := context.Background()
	// Five details and seven transitions, not the four classes and five edges.
	v := Validate(ctx, m, a, Limits{States: 5, Edges: 7, Depth: 4, Certificate: 12})
	if v.Exactness != verify.Exhaustive || v.Minimality != verify.Exhaustive || v.Checked == nil {
		t.Fatalf("unsafe exact model at inclusive limits: %+v", v)
	}
	for _, l := range []Limits{{States: 4, Depth: -1}, {Edges: 6, Depth: -1}, {Depth: 3}} {
		if v := Validate(ctx, m, a, l); v.Exactness != verify.Bounded || v.Minimality != "" || v.Checked != nil {
			t.Fatalf("%+v: %+v", l, v)
		}
	}
	v = Validate(ctx, m, a, Limits{Depth: -1, Certificate: 11})
	if v.Exactness != verify.Exhaustive || v.Minimality != verify.Bounded || v.Checked != nil {
		t.Fatalf("certificate cutoff: %+v", v)
	}
	for _, l := range []Limits{{Depth: -2}, {States: -1}, {Edges: -1}, {Timeout: -1}, {Certificate: -1}, {Predicates: -1}, {LiftSteps: -1}} {
		if v := Validate(ctx, m, a, l); v.Exactness != verify.Unsupported || v.Checked != nil {
			t.Fatalf("%+v: %+v", l, v)
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	label := m.Label
	m.Label = func(s int) StateLabel {
		if s == 4 {
			cancel()
		}
		return label(s)
	}
	if v := Validate(ctx, m, a, Limits{Depth: -1}); v.Exactness != verify.Bounded || v.Checked != nil {
		t.Fatalf("canceled on last detail: %+v", v)
	}
}

func TestValidateProgressDefaults(t *testing.T) {
	m := Model[int]{Events: []string{"Loop", "Off"}, Allowed: func(_, e int) bool { return e == 0 },
		Step: func(s, _ int) int { return s }, Label: func(int) StateLabel { return StateLabel{} }}
	a := Artifact{Quotient: Graph{Events: m.Events, Rows: []Row{{Edges: []Edge{{}}}}}, Certificate: Certificate{ClassOf: []int{0}}}
	ctx := context.Background()
	if v := Validate(ctx, m, a, Limits{}); v.Checked == nil {
		t.Fatalf("silent loop at depth zero: %+v", v)
	}
	a.Plan.Progress = "done"
	a.Quotient.Rows[0].Label.Enabled = []bool{true, false}
	a.Quotient.Rows[0].Edges[0].Taken = true
	if v := Validate(ctx, m, a, Limits{}); v.Checked == nil {
		t.Fatalf("implicit credit: %+v", v)
	}
	m.Label = func(int) StateLabel { return StateLabel{Enabled: []bool{true, true}} }
	if v := Validate(ctx, m, a, Limits{}); v.Exactness != verify.Unsupported || v.Checked != nil {
		t.Fatalf("inconsistent explicit enabledness: %+v", v)
	}
}

func TestValidateSchemaFreeObservations(t *testing.T) {
	m := Model[int]{
		Events: []string{"Set"},
		Step:   func(int, int) int { return 1 },
		Label: func(s int) StateLabel {
			phase := "Open"
			if s == 1 {
				phase = "Closed"
			}
			return StateLabel{Observation: c.Fields{"phase": phase}, Safety: []bool{s == 0}}
		},
		Output: func(int, int, int) TransitionOutput {
			return TransitionOutput{Marks: []c.Mark{{Kind: c.Effect, Name: "Set", Value: "Closed"}}, Cost: new(uint64)}
		},
	}
	q := Graph{Events: m.Events, Rows: make([]Row, 2)}
	for i := range q.Rows {
		q.Rows[i] = Row{Label: m.Label(i), Edges: []Edge{{To: 1, TransitionOutput: m.Output(i, 0, 1)}}}
	}
	a := Artifact{Quotient: q, Certificate: Certificate{ClassOf: []int{0, 1}, Tests: []Predicate{{Kind: "state", Label: &q.Rows[0].Label}}}}
	if v := Validate(context.Background(), m, a, Limits{Depth: 1}); v.Checked == nil {
		t.Fatalf("raw observations: %+v", v)
	}
	// Both sides agree on the value, but a field is missing at the successor.
	q.Rows[1].Label.Observation = c.Fields{"other": "Closed"}
	m.Label = func(s int) StateLabel { return q.Rows[s].Label }
	if v := Validate(context.Background(), m, a, Limits{Depth: 1}); v.Exactness != verify.Unsupported || v.Checked != nil {
		t.Fatalf("inconsistent schema: %+v", v)
	}
}

func TestValidateDetachesCheckedEvidence(t *testing.T) {
	for _, output := range []bool{false, true} {
		fixture := func() (Model[int], Artifact) {
			m, a := validationCycle()
			if output {
				a.Certificate.Tests[0] = Predicate{Kind: "output", Event: 1, Output: &a.Quotient.Rows[3].Edges[1].TransitionOutput}
			}
			return m, a
		}
		m, a := fixture()
		_, want := fixture()
		v := Validate(context.Background(), m, a, Limits{Depth: -1})
		if v.Checked == nil {
			t.Fatal(v)
		}
		for _, copy := range []Artifact{a, v.Checked.Artifact()} {
			p := copy.Plan
			p.Invariants[0], p.Fields[0].Name, p.Fields[0].Values[0] = "", "", ""
			p.Reads[0], p.Effects[0], p.Fairness.Weak[0], p.Fairness.Strong[0] = "", "", "", ""
			p.Candidates[0], p.Predicates[0], p.Explain[0].Event = "", "", ""
			copy.Quotient.Events[0] = ""
			r := &copy.Quotient.Rows[3]
			r.Label.Trigger, r.Label.Enabled[1], r.Label.Safety[0], r.Label.Observation["phase"] = false, false, true, ""
			r.Edges[1].To, r.Edges[1].Marks[0].Name, *r.Edges[1].Cost = 0, "", 0
			copy.Certificate.ClassOf[0], copy.Certificate.Tests[1].Child = 1, 1
			node := copy.Certificate.Tests[0]
			if output {
				node.Output.Taken, node.Output.Marks[0].Kind, *node.Output.Cost = false, "", 0
			} else {
				node.Label.Goal, node.Label.Enabled[1], node.Label.Safety[0], node.Label.Observation["phase"] = false, false, true, ""
			}
			if !reflect.DeepEqual(v.Checked.Artifact(), want) {
				t.Fatalf("mutable alias in checked evidence (output=%t)", output)
			}
		}
	}
}
