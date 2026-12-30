package lab

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/reoring/go4t/verify"
	a "github.com/reoring/go4t/verify/abstraction"
	c "github.com/reoring/go4t/verify/conformance"
	f "go4trun/finalizer"
)

// Keep the actual emitted state and the typed observation boundary. The
// laboratory's string encodings are used only by the independent oracle.
func productionComposeFinalizer(mask Profile) (a.Model[f.State], a.Plan) {
	var p a.Plan
	if mask&Safety != 0 {
		p.Invariants = []string{"safe"}
	}
	if mask&(Observation|Effects) != 0 {
		p.Conformance = "Cleanup"
	}
	if mask&Observation != 0 {
		p.Fields = []a.Field{
			{Name: "owner", Values: []string{"Bare", "Protected", "Deleting", "Released", "Replacement"}},
			{Name: "receipt", Values: []string{"Unseen", "Absent", "Granted", "Applied", "Revoked", "Closing", "Closed"}},
			{Name: "database"}, {Name: "valid"}, {Name: "held"}, {Name: "queued"}, {Name: "binding"},
		}
	}
	if mask&Effects != 0 {
		p.Effects = []string{"Primary", "Database", "ObserveProvider", "Current", "Patch", "SendApply", "SendClose"}
		p.Reads = p.Effects[:4]
	}
	if mask&Temporal != 0 {
		p.Progress = "Cleanup"
	}
	return a.Model[f.State]{
		Initial: f.Initial(), Events: names(finalEvents),
		Step: func(s f.State, e int) f.State { return f.Step(s, finalEvents[e]) },
		Label: func(s f.State) a.StateLabel {
			var l a.StateLabel
			if mask&Safety != 0 {
				l.Safety = []bool{f.Safe(s)}
			}
			if mask&Observation != 0 {
				x := f.Boundary(s)
				l.Observation = c.Fields{
					"owner": x.Owner.String(), "receipt": x.Receipt.String(),
					"database": strconv.FormatBool(x.Database), "valid": strconv.FormatBool(x.Valid),
					"held": strconv.FormatBool(x.Held), "queued": strconv.FormatBool(x.Queued), "binding": strconv.FormatBool(x.Binding),
				}
			}
			if mask&Temporal != 0 {
				l.Trigger, l.Goal = f.Deleting(s), f.Released(s)
			}
			return l
		},
		Output: func(s f.State, index int, next f.State) a.TransitionOutput {
			e := finalEvents[index]
			var out a.TransitionOutput
			if mask&Effects != 0 {
				for _, x := range f.Required(s, e, next) {
					mark := c.Mark{Kind: c.Effect, Name: x.String()}
					if slices.Contains(p.Reads, mark.Name) {
						mark.Kind = c.Read
					}
					out.Marks = append(out.Marks, mark)
				}
			}
			if mask&Temporal != 0 {
				out.Taken = f.CleanupTaken(s, e, next)
			}
			return out
		},
	}, p
}

func TestProductionComposeFinalizer(t *testing.T) {
	ctx, limits := context.Background(), a.Limits{Depth: -1}
	m, p := productionComposeFinalizer(Full)
	direct := a.Build(ctx, m, p, limits)
	raw, states := finalizer(Full)
	oracle := refine(raw.Graph())
	if direct.Checked == nil || direct.Counts.States != 748 || direct.Counts.Transitions != 11220 || direct.Counts.Classes != 260 || !slices.Equal(direct.Artifact.Certificate.ClassOf, oracle.Class) {
		t.Fatalf("direct Full differs from oracle: %+v %s", direct.Counts, direct.Reason)
	}
	var parts []a.Component[f.State]
	for _, mask := range []Profile{Safety, Observation, Effects, Temporal} {
		pm, pp := productionComposeFinalizer(mask)
		part := a.Build(ctx, pm, pp, limits)
		if part.Checked == nil {
			t.Fatalf("component %d: %s", mask, part.Reason)
		}
		parts = append(parts, a.Component[f.State]{Model: pm, Checked: part.Checked})
	}
	for _, order := range []string{"forward", "reverse"} {
		if order == "reverse" {
			slices.Reverse(parts)
		}
		got := a.Compose(ctx, m, p, limits, parts...)
		if got.Verdict != verify.Exhaustive || got.Checked == nil || got.Counts != direct.Counts || !reflect.DeepEqual(got.Artifact, direct.Artifact) {
			t.Fatalf("%s differs from direct Full: %+v %s", order, got.Counts, got.Reason)
		}
	}

	// A redirect to an earlier state of the same Temporal class preserves
	// its BFS order and its entire artifact, but changes the concrete machine.
	temporal := parts[0]
	artifact := temporal.Checked.Artifact()
	classes := artifact.Certificate.ClassOf
	for i, class := range classes {
		other := slices.Index(classes, class)
		if other == i {
			continue
		}
		for e := range finalEvents {
			step := temporal.Model.Step
			if step(states[i], e) != states[i] {
				continue
			}
			temporal.Model.Step = func(s f.State, event int) f.State {
				if s == states[i] && event == e {
					return states[other]
				}
				return step(s, event)
			}
			if v := a.Validate(ctx, temporal.Model, artifact, limits); v.Checked == nil {
				t.Fatalf("within-fiber redirect must be invisible locally: %s", v.Reason)
			}
			parts[0] = temporal
			got := a.Compose(ctx, m, p, limits, parts...)
			if got.Checked != nil || got.Artifact != nil || !strings.Contains(got.Reason, "different concrete transition") {
				t.Fatalf("within-fiber redirect: %s %s", got.Verdict, got.Reason)
			}
			return
		}
	}
	t.Fatal("no within-fiber redirect found")
}
