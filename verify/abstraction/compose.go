package abstraction

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"slices"

	c "github.com/reoring/go4t/verify/conformance"
)

// Component pairs a checked quotient with its immutable original source.
// A certificate alone cannot identify a redirect within one of its fibers.
// This is an experimental, in-process interface, not a cache key.
type Component[S comparable] struct {
	Model   Model[S]
	Checked *CheckedModel
}

// Compose experimentally joins observation contracts on the same concrete
// machine. m and p describe the requested union, including invariant order.
// The detail walk checks source identity; only component rows construct the
// quotient. No result or source identity is retained between calls.
func Compose[S comparable](ctx context.Context, m Model[S], p Plan, l Limits, parts ...Component[S]) Result {
	if ctx == nil || l.Depth < -1 || l.Timeout < 0 || l.States < 0 || l.Edges < 0 || l.Predicates < 0 || l.Certificate < 0 || l.LiftSteps < 0 {
		return failed(errors.New("invalid abstraction context or limits"))
	}
	if l.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, l.Timeout)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return failed(err)
	}
	if len(parts) == 0 {
		return failed(errors.New("composition needs a checked component"))
	}
	detail, states, err := discover(ctx, m, p, l)
	if err != nil {
		return failed(err)
	}
	views := make([]composeView, len(parts))
	for i, part := range parts {
		if err := composeCompatible(ctx, detail, states, part); err != nil {
			return failed(fmt.Errorf("component %d: %w", i, err))
		}
		views[i].a = &part.Checked.artifact
	}
	if err := composeScopes(ctx, p, detail.Rows[0].Label, views); err != nil {
		return failed(err)
	}
	a, err := composeTuples(ctx, p, views, len(detail.Rows[0].Label.Safety))
	if err != nil {
		return failed(err)
	}
	if err := composeLift(ctx, a.Quotient, views, l); err != nil {
		return failed(err)
	}
	// The wire grammar has no projection operator. Supply one ordinary DAG
	// only after the independently lifted component DAGs separate the join.
	a.Certificate.Tests, err = basis(ctx, a.Quotient, l)
	if err != nil {
		return failed(err)
	}
	return Run(ctx, m, Request{Plan: p, Limits: l, Check: &a})
}

// Starting from a common initial value, equal concrete destinations for
// every allowed input imply the very same BFS order, not just isomorphic IDs.
func composeCompatible[S comparable](ctx context.Context, detail Graph, states []S, part Component[S]) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if part.Checked == nil {
		return errors.New("missing checked quotient")
	}
	m, a := part.Model, &part.Checked.artifact
	if err := validModel(m); err != nil {
		return err
	}
	ids := a.Certificate.ClassOf
	if m.Initial != states[0] || len(ids) != len(states) || len(a.Quotient.Rows) == 0 {
		return errors.New("different concrete domain or initial state")
	}
	if !slices.Equal(m.Events, detail.Events) || !slices.Equal(m.Events, a.Quotient.Events) {
		return errors.New("different event alphabet or order")
	}
	for i, s := range states {
		if err := ctx.Err(); err != nil {
			return err
		}
		r := a.Quotient.Rows[ids[i]]
		label := m.Label(s)
		if a.Plan.Progress != "" && label.Enabled == nil {
			label.Enabled = r.Label.Enabled // checked credit is compared below
		}
		if !label.Equal(r.Label) || a.Plan.Progress == "" && label.Enabled != nil {
			return fmt.Errorf("stale label at detail %d", i)
		}
		row := detail.Rows[i].Edges
		if len(row) != len(r.Edges) {
			return fmt.Errorf("different allowedness at detail %d", i)
		}
		j := 0
		for e, name := range m.Events {
			if err := ctx.Err(); err != nil {
				return err
			}
			allowed := j < len(row) && row[j].Event == e
			if allowed != (m.Allowed == nil || m.Allowed(s, e)) || allowed && r.Edges[j].Event != e {
				return fmt.Errorf("different allowedness at detail %d/%s", i, name)
			}
			if !allowed {
				continue
			}
			to, edge := row[j].To, r.Edges[j]
			if m.Step(s, e) != states[to] || edge.To != ids[to] {
				return fmt.Errorf("different concrete transition at detail %d/%s", i, name)
			}
			out := TransitionOutput{Taken: a.Plan.Progress != ""}
			if m.Output != nil {
				out = m.Output(s, e, states[to])
			}
			if !out.Equal(edge.TransitionOutput) {
				return fmt.Errorf("stale output at detail %d/%s", i, name)
			}
			j++
		}
	}
	return nil
}

// Intern only tuples witnessed at a common detail. Each coordinate has a
// fixed width, so concatenation cannot alias two different tuples.
func composeTuples(ctx context.Context, p Plan, views []composeView, safety int) (Artifact, error) {
	first := views[0].a
	class := make([]int, len(first.Certificate.ClassOf))
	ids := make(map[string]int)
	key := make([]byte, 0, 8*len(views))
	for i := range class {
		if err := ctx.Err(); err != nil {
			return Artifact{}, err
		}
		key = key[:0]
		for _, v := range views {
			key = binary.LittleEndian.AppendUint64(key, uint64(v.a.Certificate.ClassOf[i]))
		}
		id, ok := ids[string(key)]
		if !ok {
			id = len(ids)
			ids[string(key)] = id
		}
		class[i] = id
	}
	q := Graph{Events: slices.Clone(first.Quotient.Events), Rows: make([]Row, 0, len(ids))}
	rows := make([]Row, len(views))
	for i, id := range class {
		if err := ctx.Err(); err != nil {
			return Artifact{}, err
		}
		if id != len(q.Rows) {
			continue
		}
		var label StateLabel
		if safety > 0 {
			label.Safety = make([]bool, safety)
		}
		for k, v := range views {
			rows[k] = v.a.Quotient.Rows[v.a.Certificate.ClassOf[i]]
			x := rows[k].Label
			if len(x.Observation) > 0 {
				if label.Observation == nil {
					label.Observation = make(c.Fields)
				}
				maps.Copy(label.Observation, x.Observation)
			}
			for j, pos := range v.safety {
				label.Safety[pos] = x.Safety[j]
			}
			if v.progress {
				label.Trigger, label.Goal, label.Enabled = x.Trigger, x.Goal, x.Enabled
			}
		}
		// Projecting back checks every shared role, regardless of write order.
		for k, v := range views {
			if !v.labelEqual(label, rows[k].Label) {
				return Artifact{}, fmt.Errorf("incompatible state observations at class %d", id)
			}
		}
		label.Enabled = slices.Clone(label.Enabled)
		r := Row{Label: label, Edges: make([]Edge, len(rows[0].Edges))}
		for j, base := range rows[0].Edges {
			if err := ctx.Err(); err != nil {
				return Artifact{}, err
			}
			key = key[:0]
			var out TransitionOutput
			for k, v := range views {
				e := rows[k].Edges[j] // same sparse event order checked on every detail
				key = binary.LittleEndian.AppendUint64(key, uint64(e.To))
				if v.marks {
					out.Marks = e.Marks
				}
				if v.cost {
					out.Cost = e.Cost
				}
				if v.progress {
					out.Taken = e.Taken
				}
			}
			to, ok := ids[string(key)]
			if !ok {
				return Artifact{}, fmt.Errorf("unrealized successor at class %d/%s", id, q.Events[base.Event])
			}
			for k, v := range views {
				if !v.project(out).Equal(rows[k].Edges[j].TransitionOutput) {
					return Artifact{}, fmt.Errorf("incompatible outputs at class %d/%s", id, q.Events[base.Event])
				}
			}
			r.Edges[j] = Edge{Event: base.Event, To: to, TransitionOutput: validationOutputCopy(out)}
		}
		q.Rows = append(q.Rows, r)
	}
	return Artifact{Plan: p, Quotient: q, Certificate: Certificate{ClassOf: class}}, nil
}
