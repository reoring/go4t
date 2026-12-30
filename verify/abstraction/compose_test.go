package abstraction

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/reoring/go4t/verify"
	c "github.com/reoring/go4t/verify/conformance"
)

// Both parts see the period-2 refusal. The left observes period 3 in state
// and cost; only the right's ordered outputs expose period 7. Neither part
// separates the 42-cycle alone; the reachable join is half the raw product.
func composeCycle(left, right bool) (Model[int], Plan) {
	var p Plan
	if right {
		p.Invariants = append(p.Invariants, "right")
		p.Effects = []string{"A", "B"}
	}
	if left {
		p.Invariants = append(p.Invariants, "left")
		p.Cost, p.Progress = true, "tick"
	}
	return Model[int]{
		Events:  []string{"probe", "advance"},
		Allowed: func(s, e int) bool { return e == 1 || s%2 == 0 },
		Step:    func(s, e int) int { return (s + e) % 42 },
		Label: func(s int) StateLabel {
			var label StateLabel
			if right {
				label.Safety = append(label.Safety, false)
			}
			if left {
				label.Safety = append(label.Safety, s%3 != 1)
				label.Observation = c.Fields{"phase": strconv.Itoa(s % 3)}
				label.Trigger, label.Goal = s%3 == 0, s%3 == 2
			}
			return label
		},
		Output: func(s, e, next int) TransitionOutput {
			var out TransitionOutput
			if right && e == 1 && s%7 == 0 {
				out.Marks = []c.Mark{{Kind: c.Effect, Name: "A"}, {Kind: c.Effect, Name: "B"}}
			}
			if left {
				cost := uint64(s % 3)
				out.Cost, out.Taken = &cost, e == 1
			}
			return out
		},
	}, p
}

func composeChecked(t *testing.T, m Model[int], p Plan) Component[int] {
	t.Helper()
	r := Build(context.Background(), m, p, Limits{Depth: -1})
	if r.Checked == nil {
		t.Fatal(r.Reason)
	}
	return Component[int]{Model: m, Checked: r.Checked}
}

func TestComposeLiftAndBounds(t *testing.T) {
	ctx, l := context.Background(), Limits{Depth: -1}
	x, px := composeCycle(true, false)
	y, py := composeCycle(false, true)
	left, right := composeChecked(t, x, px), composeChecked(t, y, py)
	m, p := composeCycle(true, true)
	direct := Build(ctx, m, p, l)
	joined := Compose(ctx, m, p, l, left, right)
	if joined.Checked == nil || joined.Counts.Classes != 42 || !reflect.DeepEqual(joined.Artifact, direct.Artifact) {
		t.Fatalf("joint cycle differs from direct: %+v %s", joined.Counts, joined.Reason)
	}
	// A repeated role must agree, not be appended or double-counted.
	again := Compose(ctx, m, p, l, right, left, right)
	if !reflect.DeepEqual(again.Artifact, joined.Artifact) {
		t.Fatalf("agreeing overlap: %s", again.Reason)
	}
	q := joined.Artifact.Quotient
	views := []composeView{{a: &left.Checked.artifact}, {a: &right.Checked.artifact}}
	if err := composeScopes(ctx, p, q.Rows[0].Label, views); err != nil {
		t.Fatal(err)
	}
	if err := composeLift(ctx, q, views[:1], l); err == nil || !strings.Contains(err.Error(), "identical lifted vectors") {
		t.Fatalf("incomplete lift: %v", err)
	}
	// Charge the sum of component DAGs on the joint domain. Duplicate
	// observations do not make the work of lifting their DAG disappear.
	l.Certificate = len(q.Rows)*(len(views[0].a.Certificate.Tests)+2*len(views[1].a.Certificate.Tests)) - 1
	cut := Compose(ctx, m, p, l, right, left, right)
	if cut.Verdict != verify.Bounded || cut.Artifact != nil || cut.Checked != nil || !strings.Contains(cut.Reason, "lifted certificate") {
		t.Fatalf("lift budget: %s %s", cut.Verdict, cut.Reason)
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	if got := Compose(ctx, m, p, l, left, right); got.Verdict != verify.Bounded || got.Checked != nil || got.Artifact != nil {
		t.Fatalf("cancelled composition: %s %s", got.Verdict, got.Reason)
	}
}

func TestComposeRejectsIncompatibleComponents(t *testing.T) {
	ctx, l := context.Background(), Limits{Depth: -1}
	m, p := composeCycle(true, true)
	good := composeChecked(t, m, p)
	reject := func(name, reason string, bad Component[int]) {
		t.Helper()
		// Putting good last catches a silent last-writer-wins merge.
		got := Compose(ctx, m, p, l, bad, good)
		if got.Verdict != verify.Unsupported || got.Checked != nil || got.Artifact != nil || !strings.Contains(got.Reason, reason) {
			t.Fatalf("%s: %s %s", name, got.Verdict, got.Reason)
		}
	}
	bad := good
	bad.Model.Initial = 1
	reject("initial", "initial state", bad)
	bad = good
	bad.Model.Events = []string{"advance", "probe"}
	reject("alphabet", "alphabet", bad)
	bad = good
	bad.Model.Allowed = nil
	reject("refused probe became a silent loop", "allowedness", bad)
	bad = good
	bad.Model.Step = func(s, e int) int { return (s + 5*e) % 42 }
	reject("permuted details", "concrete transition", bad)
	bad = good
	bad.Model.Label = func(s int) StateLabel {
		x := m.Label(s)
		x.Observation["phase"] = "changed"
		return x
	}
	reject("stale evidence", "stale label", bad)
	reject("overlapping field", "incompatible state observations", composeChecked(t, bad.Model, p))
	bad = good
	bad.Model.Output = func(s, e, next int) TransitionOutput {
		x := m.Output(s, e, next)
		x.Taken = true
		return x
	}
	reject("credit on silent probe", "incompatible state observations", composeChecked(t, bad.Model, p))
	bad.Model.Output = func(s, e, next int) TransitionOutput {
		x := m.Output(s, e, next)
		(*x.Cost)++
		return x
	}
	reject("declared cost", "incompatible outputs", composeChecked(t, bad.Model, p))
	bad.Model.Output = func(s, e, next int) TransitionOutput {
		x := m.Output(s, e, next)
		slices.Reverse(x.Marks)
		return x
	}
	reject("mark order", "incompatible outputs", composeChecked(t, bad.Model, p))
	artifact := good.Checked.Artifact()
	artifact.Certificate.Tests = nil
	if v := Validate(ctx, m, artifact, l); v.Checked != nil || v.Exactness != verify.Exhaustive || v.Minimality == verify.Exhaustive {
		t.Fatalf("missing separators: %+v", v)
	}
	// Agreement of the components is not a substitute for checking the
	// requested union against fresh callbacks.
	if got := Compose(ctx, bad.Model, p, l, good); got.Checked != nil || got.Artifact != nil || !strings.Contains(got.Reason, "output differs") {
		t.Fatalf("stale union: %s %s", got.Verdict, got.Reason)
	}
}
