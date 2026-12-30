package verification

import (
	"context"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/verify"
	a "github.com/reoring/go4t/verify/abstraction"
	c "github.com/reoring/go4t/verify/conformance"
	"github.com/reoring/go4t/verify/temporal"
)

func TestAbstractionCompiledBoundary(t *testing.T) {
	req := abstractionRequest(t, abstractionModel, abstractionDirectives)
	req.Request.Plan.Auto = true
	r, err := Abstraction(context.Background(), req)
	if err != nil || r.Verdict != verify.Exhaustive || !contract.ValidSHA256(r.Subject) || r.Artifact == nil {
		t.Fatalf("generation: %+v, %v", r, err)
	}
	q := r.Artifact.Quotient
	if len(q.Rows) != 2 || !slices.Equal(q.Events, []string{"Patch", "Idle", "Blocked"}) || r.Counts.Transitions != 4 {
		t.Fatalf("wrong guarded graph: %+v", q)
	}
	first, last := q.Rows[0], q.Rows[1]
	if !maps.Equal(first.Label.Observation, c.Fields{"isReady": "false", "phase": "Waiting"}) ||
		!slices.Equal(first.Label.Safety, []bool{true, false}) || !slices.Equal(last.Label.Safety, []bool{false, true}) ||
		!first.Label.Trigger || first.Label.Goal || last.Label.Trigger || !last.Label.Goal ||
		!slices.Equal(first.Label.Enabled, []bool{true, true, false}) || !slices.Equal(last.Label.Enabled, []bool{false, true, false}) {
		t.Fatalf("wrong state labels: %+v, %+v", first.Label, last.Label)
	}
	read := c.Mark{Kind: c.Read, Name: "Inspect"}
	want := []c.Mark{read, {Kind: c.Effect, Name: "Attempt"}, {Kind: c.Effect, Name: "Reject"}, read}
	x, ok := first.Edge(0)
	y, again := last.Edge(0)
	if !ok || !again || !x.Taken || y.Taken || !slices.Equal(x.Marks, want) || len(y.Marks) != 0 ||
		x.Cost == nil || *x.Cost != math.MaxInt64 || y.Cost == nil || *y.Cost != 0 {
		t.Fatalf("wrong checkpoint order, cost or credit: %+v, %+v", x, y)
	}
	if d := r.Diagnostics; d == nil || len(d.Guards) != 1 || d.Guards[0].Status != "MATCH" ||
		!slices.ContainsFunc(d.Fields, func(f a.Relevance) bool { return f.Field == "flags.armed" }) {
		t.Fatalf("missing attempt or nested state facts: %+v", d)
	}
	// The check must return the independently verified artifact. Query
	// fairness is applied only to the lifted property, not to the subject.
	req.Request.Check = r.Artifact
	req.Request.Progress = &temporal.Options{Depth: -1, Fairness: r.Artifact.Plan.Fairness, Candidates: r.Artifact.Plan.Candidates}
	checked, err := Abstraction(context.Background(), req)
	if err != nil || checked.Verdict != verify.Exhaustive || checked.Subject != r.Subject ||
		!reflect.DeepEqual(checked.Artifact, r.Artifact) || checked.Progress == nil || checked.Progress.Verdict != verify.Exhaustive {
		t.Fatalf("revalidation with declared fairness: %+v, %v", checked, err)
	}
}

func TestAbstractionRejectsNegativeCost(t *testing.T) {
	model := strings.Replace(abstractionModel, "else { 0 }", "else { 0 - 1 }", 1)
	req := abstractionRequest(t, model, abstractionDirectives)
	req.Request.Plan = a.Plan{Conformance: "Sync"}
	r, err := Abstraction(context.Background(), req)
	if err != nil || r.Verdict != verify.Unsupported || r.Reason != "negative model cost" || r.Artifact != nil {
		t.Fatalf("late negative budget must discard all evidence: %+v, %v", r, err)
	}
}
