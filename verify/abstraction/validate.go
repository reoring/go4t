package abstraction

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/reoring/go4t/verify"
)

// Validate checks correspondence against the original model, then checks the
// separating tests. Exactness does not assert that any invariant is true.
func Validate[S comparable](ctx context.Context, m Model[S], a Artifact, l Limits) Validation {
	if ctx == nil || l.States < 0 || l.Edges < 0 || l.Depth < -1 || l.Timeout < 0 || l.Certificate < 0 || l.Predicates < 0 || l.LiftSteps < 0 {
		return Validation{Exactness: verify.Unsupported, Reason: "invalid validation context or limits"}
	}
	if l.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, l.Timeout)
		defer cancel()
	}
	if err := validateExact(ctx, m, a, l); err != nil {
		return Validation{Exactness: failure(err), Reason: err.Error()}
	}
	if err := checkBasis(ctx, a.Quotient, a.Certificate.Tests, l); err != nil {
		return Validation{Exactness: verify.Exhaustive, Minimality: failure(err), Reason: err.Error()}
	}
	checked := &CheckedModel{artifact: validationCopy(a)}
	if err := ctx.Err(); err != nil {
		return Validation{Exactness: verify.Exhaustive, Minimality: failure(err), Reason: err.Error()}
	}
	return Validation{Exactness: verify.Exhaustive, Minimality: verify.Exhaustive, Checked: checked}
}

// Queue only concrete values. A claimed class or successor must never decide
// which states to visit, including for nonrepresentative members of a class.
func validateExact[S comparable](ctx context.Context, m Model[S], a Artifact, l Limits) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validModel(m); err != nil {
		return err
	}
	q, classes := a.Quotient, a.Certificate.ClassOf
	if !slices.Equal(m.Events, q.Events) {
		return fmt.Errorf("quotient event alphabet or order differs from model")
	}
	if len(classes) == 0 || len(q.Rows) == 0 {
		return fmt.Errorf("missing initial class")
	}
	var enabled []bool
	if a.Plan.Progress != "" {
		enabled = make([]bool, len(m.Events))
	}
	states := []S{m.Initial}
	ids := map[S]int{m.Initial: 0}
	nextClass, transitions := 0, 0
	for from, end, depth := 0, 1, 0; from < len(states); from++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if from == end {
			end, depth = len(states), depth+1
		}
		class := classes[from]
		if class < 0 || class > nextClass || class >= len(q.Rows) {
			return fmt.Errorf("invalid class %d at detail %d (next class %d)", class, from, nextClass)
		}
		r := q.Rows[class]
		if class == nextClass {
			if err := validRow(r, a.Plan, len(m.Events)); err != nil {
				return fmt.Errorf("class %d: %w", class, err)
			}
			if len(r.Label.Safety) != len(q.Rows[0].Label.Safety) {
				return fmt.Errorf("class %d: inconsistent safety schema", class)
			}
			if class != 0 && len(a.Plan.Fields) == 0 && !graphSameFields(r.Label.Observation, q.Rows[0].Label.Observation) {
				return fmt.Errorf("class %d: inconsistent observation schema", class)
			}
			nextClass++
		}

		s, slot := states[from], 0
		for event, name := range m.Events {
			if err := ctx.Err(); err != nil {
				return err
			}
			allowed := m.Allowed == nil || m.Allowed(s, event)
			present := slot < len(r.Edges) && r.Edges[slot].Event == event
			if allowed != present {
				return fmt.Errorf("detail %d/class %d/%s: allowedness differs", from, class, name)
			}
			if !allowed {
				if enabled != nil {
					enabled[event] = false
				}
				continue
			}
			if l.Edges > 0 && transitions == l.Edges {
				return fmt.Errorf("%w: edge limit", ErrLimit)
			}
			transitions++
			edge := r.Edges[slot]
			slot++
			next := m.Step(s, event)
			to, known := ids[next]
			if !known {
				if depth == l.Depth {
					return fmt.Errorf("%w: depth limit", ErrLimit)
				}
				if len(states) == l.States {
					return fmt.Errorf("%w: state limit", ErrLimit)
				}
				to = len(states)
				if to == len(classes) {
					return fmt.Errorf("missing class for detail %d", to)
				}
				ids[next] = to
				states = append(states, next)
			}
			if edge.To < 0 || edge.To >= len(q.Rows) || edge.To != classes[to] {
				return fmt.Errorf("detail %d/class %d/%s: successor class differs", from, class, name)
			}
			out := TransitionOutput{Taken: enabled != nil}
			if m.Output != nil {
				out = m.Output(s, event, next)
			}
			if !edge.TransitionOutput.Equal(out) {
				return fmt.Errorf("detail %d/class %d/%s: output differs", from, class, name)
			}
			if enabled != nil {
				enabled[event] = out.Taken
			}
		}
		label := m.Label(s)
		if label.Enabled != nil && (enabled == nil || !slices.Equal(label.Enabled, enabled)) {
			return fmt.Errorf("detail %d: inconsistent enabledness", from)
		}
		label.Enabled = enabled
		if !r.Label.Equal(label) {
			return fmt.Errorf("detail %d/class %d: state label differs", from, class)
		}
	}
	if len(states) != len(classes) {
		return fmt.Errorf("class map has %d entries for %d reachable states", len(classes), len(states))
	}
	if nextClass != len(q.Rows) {
		return fmt.Errorf("class image covers %d of %d rows", nextClass, len(q.Rows))
	}
	return ctx.Err()
}

// Artifact returns a detached copy. Mutating it cannot change checked evidence.
func (m *CheckedModel) Artifact() Artifact {
	return validationCopy(m.artifact)
}

func validationCopy(a Artifact) Artifact {
	p := &a.Plan
	p.Invariants = slices.Clone(p.Invariants)
	p.Fields = slices.Clone(p.Fields)
	for i := range p.Fields {
		p.Fields[i].Values = slices.Clone(p.Fields[i].Values)
	}
	p.Effects = slices.Clone(p.Effects)
	p.Reads = slices.Clone(p.Reads)
	p.Fairness.Weak = slices.Clone(p.Fairness.Weak)
	p.Fairness.Strong = slices.Clone(p.Fairness.Strong)
	p.Candidates = slices.Clone(p.Candidates)
	p.Predicates = slices.Clone(p.Predicates)
	p.Explain = slices.Clone(p.Explain)

	q := &a.Quotient
	q.Events = slices.Clone(q.Events)
	q.Rows = slices.Clone(q.Rows)
	for i := range q.Rows {
		r := &q.Rows[i]
		r.Label = validationLabelCopy(r.Label)
		r.Edges = slices.Clone(r.Edges)
		for j := range r.Edges {
			e := &r.Edges[j]
			e.TransitionOutput = validationOutputCopy(e.TransitionOutput)
		}
	}

	c := &a.Certificate
	c.ClassOf = slices.Clone(c.ClassOf)
	c.Tests = slices.Clone(c.Tests)
	for i := range c.Tests {
		t := &c.Tests[i]
		if t.Label != nil {
			label := validationLabelCopy(*t.Label)
			t.Label = &label
		}
		if t.Output != nil {
			out := validationOutputCopy(*t.Output)
			t.Output = &out
		}
	}
	return a
}

func validationLabelCopy(l StateLabel) StateLabel {
	l.Observation = maps.Clone(l.Observation)
	l.Safety = slices.Clone(l.Safety)
	l.Enabled = slices.Clone(l.Enabled)
	return l
}

func validationOutputCopy(o TransitionOutput) TransitionOutput {
	o.Marks = slices.Clone(o.Marks)
	if o.Cost != nil {
		cost := *o.Cost
		o.Cost = &cost
	}
	return o
}
