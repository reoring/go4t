package abstraction

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// A view lists coordinates in the component's order. Checkpoints are one
// ordered stream: two partial streams cannot identify their interleaving.
type composeView struct {
	a                     *Artifact
	safety                []int
	progress, marks, cost bool
}

func composeScopes(ctx context.Context, p Plan, initial StateLabel, views []composeView) error {
	covered := make([]bool, len(initial.Safety))
	schema := make(map[string][]string)
	for _, f := range p.Fields {
		schema[f.Name] = f.Values
	}
	var progress, marks, cost bool
	for i := range views {
		if err := ctx.Err(); err != nil {
			return err
		}
		v := &views[i]
		plan, rows := v.a.Plan, v.a.Quotient.Rows
		if plan.Progress != "" && plan.Progress != p.Progress || plan.Conformance != "" && plan.Conformance != p.Conformance {
			return fmt.Errorf("component %d: different observation contract", i)
		}
		for _, f := range plan.Fields {
			if values, ok := schema[f.Name]; ok && !slices.Equal(values, f.Values) {
				return fmt.Errorf("incompatible schema for field %q", f.Name)
			}
			schema[f.Name] = f.Values
		}
		if len(plan.Effects) != 0 && (!slices.Equal(plan.Effects, p.Effects) || !slices.Equal(plan.Reads, p.Reads)) {
			return errors.New("incompatible checkpoint vocabulary")
		}
		for j := range rows[0].Label.Safety {
			pos := j
			if len(plan.Invariants) != 0 {
				pos = slices.Index(p.Invariants, plan.Invariants[j])
			} else if len(p.Invariants) != 0 || len(rows[0].Label.Safety) != len(covered) {
				return errors.New("ambiguous unnamed invariant projection")
			}
			if pos < 0 || pos >= len(covered) {
				return errors.New("invariant absent from composition plan")
			}
			covered[pos] = true
			v.safety = append(v.safety, pos)
		}
		v.progress, v.marks, v.cost = plan.Progress != "", len(plan.Effects) > 0, plan.Cost
		progress = progress || v.progress
		// Go callbacks can supply outputs without a source-level schema.
		for _, r := range rows {
			if err := ctx.Err(); err != nil {
				return err
			}
			v.progress = v.progress || r.Label.Trigger || r.Label.Goal
			for _, e := range r.Edges {
				v.marks = v.marks || len(e.Marks) != 0
				v.cost = v.cost || e.Cost != nil
				v.progress = v.progress || e.Taken
			}
		}
		marks, cost = marks || v.marks, cost || v.cost
	}
	if slices.Contains(covered, false) || p.Progress != "" && !progress || p.Cost && !cost || len(p.Effects) > 0 && !marks {
		return errors.New("composition missing a requested observation role")
	}
	return nil
}

// Compare the projection of x with a component label, without materializing
// a copy of its observation map and safety vector for each test evaluation.
func (v composeView) labelEqual(x, want StateLabel) bool {
	fields := v.a.Quotient.Rows[0].Label.Observation
	if len(want.Observation) != len(fields) || len(want.Safety) != len(v.safety) {
		return false
	}
	for name := range fields {
		value, ok := want.Observation[name]
		got, present := x.Observation[name]
		if !ok || !present || got != value {
			return false
		}
	}
	for j, pos := range v.safety {
		if x.Safety[pos] != want.Safety[j] {
			return false
		}
	}
	if !v.progress {
		return !want.Trigger && !want.Goal && len(want.Enabled) == 0
	}
	return x.Trigger == want.Trigger && x.Goal == want.Goal && slices.Equal(x.Enabled, want.Enabled)
}

func (v composeView) project(out TransitionOutput) TransitionOutput {
	if !v.marks {
		out.Marks = nil
	}
	if !v.cost {
		out.Cost = nil
	}
	if !v.progress {
		out.Taken = false
	}
	return out
}

// Evaluate the checked DAGs on joint states, not their component class IDs.
// A preimage follows a joint edge and reads an earlier bit of this same DAG.
func composeLift(ctx context.Context, q Graph, views []composeView, l Limits) error {
	capacity, err := certificateCapacity(ctx, q, l)
	if err != nil {
		return err
	}
	n := len(q.Rows)
	tests := 0
	for _, v := range views {
		k := len(v.a.Certificate.Tests)
		if k > capacity-tests {
			return fmt.Errorf("%w: lifted certificate cells", ErrLimit)
		}
		tests += k
	}
	width := 0
	if tests != 0 {
		width = 1 + (tests-1)/8
	}
	bits := make([]byte, width*n)
	base := 0
	for _, v := range views {
		for j, test := range v.a.Certificate.Tests {
			if err := certificateNode(test, j, len(q.Events)); err != nil {
				return err
			}
			col := base + j
			for i, r := range q.Rows {
				if err := ctx.Err(); err != nil {
					return err
				}
				var hit bool
				if test.Kind == "state" {
					hit = v.labelEqual(r.Label, *test.Label)
				} else if edge, ok := r.Edge(test.Event); ok {
					switch test.Kind {
					case "allowed":
						hit = true
					case "output":
						hit = v.project(edge.TransitionOutput).Equal(*test.Output)
					case "pre":
						child := base + test.Child
						hit = bits[edge.To*width+child/8]&(1<<(child%8)) != 0
					}
				}
				if hit {
					bits[i*width+col/8] |= 1 << (col % 8)
				}
			}
		}
		base += len(v.a.Certificate.Tests)
	}
	seen := make(map[string]int, n)
	for i := range q.Rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		vector := bits[i*width : (i+1)*width]
		if j, ok := seen[string(vector)]; ok {
			return fmt.Errorf("identical lifted vectors for classes %d and %d", j, i)
		}
		seen[string(vector)] = i
	}
	return nil
}
