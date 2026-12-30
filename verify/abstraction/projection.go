package abstraction

import (
	"context"
	"reflect"
	"slices"

	"github.com/reoring/go4t/verify"
)

// ProjectionReport concerns whether the supplied projection retains enough
// information to determine the new checked class. It does not certify an old
// transition table, or require a finer projection to itself be stable.
type ProjectionReport struct {
	Verdict    verify.Verdict `json:"verdict"`
	Reason     string         `json:"reason,omitempty"`
	Left       []string       `json:"left,omitempty"`
	Right      []string       `json:"right,omitempty"`
	Difference *Contrast      `json:"difference,omitempty"`
}

// DiagnoseProjection tries an earlier projection function on the current
// model, not an old certificate on a different subject. Two access histories
// and a common distinguishing continuation explain a failed merge. Projection
// keys must be immutable comparable values and never appear in the report.
func DiagnoseProjection[S, P comparable](ctx context.Context, m Model[S], checked *CheckedModel, project func(S) P, l Limits) ProjectionReport {
	if ctx == nil || checked == nil || project == nil || l.Timeout < 0 {
		return ProjectionReport{Verdict: verify.Unsupported, Reason: "missing model, projection or context, or invalid timeout"}
	}
	if l.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, l.Timeout)
		defer cancel()
	}
	art := checked.artifact
	v := Validate(ctx, m, art, l)
	if v.Checked == nil {
		verdict := v.Exactness
		if verdict == verify.Exhaustive {
			verdict = v.Minimality
		}
		return ProjectionReport{Verdict: verdict, Reason: v.Reason}
	}
	g, states, err := discover(ctx, m, art.Plan, l)
	if err != nil {
		return ProjectionReport{Verdict: failure(err), Reason: err.Error()}
	}
	seen := make(map[P]int)
	classes := art.Certificate.ClassOf
	for i, s := range states {
		if err := ctx.Err(); err != nil {
			return ProjectionReport{Verdict: verify.Bounded, Reason: err.Error()}
		}
		key := project(s)
		if !reflect.ValueOf(key).Comparable() || key != key {
			return ProjectionReport{Verdict: verify.Unsupported, Reason: "projection must produce reflexive comparable keys"}
		}
		j, known := seen[key]
		if !known {
			seen[key] = i
			continue
		}
		if classes[i] == classes[j] {
			continue
		}
		contrast := Distinguish(ctx, checked, classes[j], classes[i], l)
		if contrast.Verdict != verify.Counterexample {
			return ProjectionReport{Verdict: contrast.Verdict, Reason: contrast.Reason}
		}
		// IDs follow discovery order, so the first incoming edge to each
		// new row recovers a shortest concrete access tree.
		type link struct{ from, event int }
		tree := make([]link, 1, i+1)
		for from, row := range g.Rows {
			if len(tree) > i {
				break
			}
			for _, edge := range row.Edges {
				if edge.To == len(tree) {
					tree = append(tree, link{from, edge.Event})
				}
			}
		}
		path := func(at int) []string {
			var events []string
			for at != 0 {
				events = append(events, g.Events[tree[at].event])
				at = tree[at].from
			}
			slices.Reverse(events)
			return events
		}
		return ProjectionReport{Verdict: verify.Counterexample, Left: path(j), Right: path(i), Difference: &contrast}
	}
	return ProjectionReport{Verdict: verify.Exhaustive}
}
