package abstraction

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	c "github.com/reoring/go4t/verify/conformance"
	"github.com/reoring/go4t/verify/temporal"
)

// comparable alone admits reference identity, interfaces with unhashable
// dynamic values, and non-reflexive keys such as NaNs.
func graphValueType(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Bool, reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	case reflect.Array:
		return graphValueType(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if !graphValueType(t.Field(i).Type) {
				return false
			}
		}
		return true
	}
	return false
}

func graphName(s string) bool { return utf8.ValidString(s) && strings.TrimSpace(s) != "" }

func validModel[S comparable](m Model[S]) error {
	if !graphValueType(reflect.TypeFor[S]()) || m.Step == nil || m.Label == nil {
		return errors.New("expected immutable value state, step and label")
	}
	if len(m.Events) == 0 {
		return errors.New("empty event alphabet")
	}
	seen := make(map[string]bool, len(m.Events))
	for _, name := range m.Events {
		if !graphName(name) || name == temporal.Terminal || seen[name] {
			return fmt.Errorf("invalid or duplicate event %q", name)
		}
		seen[name] = true
	}
	return nil
}

// A Go model may provide observations without a source-level schema. In
// that case the first row fixes the keys, not the set of possible values.
func graphSameFields(a, b c.Fields) bool {
	if len(a) != len(b) {
		return false
	}
	for name := range a {
		if _, ok := b[name]; !ok {
			return false
		}
	}
	return true
}

// validRow checks one sparse row. The caller owns destination bounds and
// consistency across rows; a missing slot is a refusal, not an empty edge.
func validRow(r Row, p Plan, events int) error {
	l := r.Label
	if len(p.Invariants) != 0 && len(l.Safety) != len(p.Invariants) {
		return errors.New("wrong invariant count")
	}
	if p.Progress == "" && l.Enabled != nil || p.Progress != "" && len(l.Enabled) != events {
		return errors.New("wrong enabledness width")
	}
	if len(p.Fields) != 0 {
		if len(l.Observation) != len(p.Fields) {
			return errors.New("wrong observation schema")
		}
		for i, f := range p.Fields {
			v, ok := l.Observation[f.Name]
			if !ok || !graphName(f.Name) || !utf8.ValidString(v) ||
				len(f.Values) == 0 && v != "true" && v != "false" ||
				len(f.Values) != 0 && !slices.Contains(f.Values, v) {
				return fmt.Errorf("invalid observation field %q", f.Name)
			}
			for _, other := range p.Fields[:i] {
				if other.Name == f.Name {
					return fmt.Errorf("duplicate observation field %q", f.Name)
				}
			}
		}
	} else {
		for name, v := range l.Observation {
			if !graphName(name) || !utf8.ValidString(v) {
				return errors.New("invalid observation")
			}
		}
	}
	last := -1
	for _, e := range r.Edges {
		if e.Event <= last || e.Event >= events {
			return fmt.Errorf("invalid or unordered event index %d", e.Event)
		}
		last = e.Event
		if p.Cost && e.Cost == nil {
			return errors.New("missing declared cost")
		}
		for _, mark := range e.Marks {
			if !c.IsValidMark(mark) || !graphName(mark.Name) || !utf8.ValidString(mark.Target) ||
				!utf8.ValidString(mark.Stage) || !utf8.ValidString(mark.Value) {
				return errors.New("invalid checkpoint")
			}
			if len(p.Effects) != 0 && (!slices.Contains(p.Effects, mark.Name) ||
				(mark.Kind == c.Read) != slices.Contains(p.Reads, mark.Name)) {
				return errors.New("checkpoint outside declared effects or reads")
			}
		}
	}
	at := 0
	for event, enabled := range l.Enabled {
		present := at < len(r.Edges) && r.Edges[at].Event == event
		if enabled != (present && r.Edges[at].Taken) {
			return fmt.Errorf("inconsistent enabledness for event %d", event)
		}
		if present {
			at++
		}
	}
	return nil
}

// discover assigns IDs in BFS and alphabet order. Depth bounds first
// discovery only: every edge closing at the frontier still belongs to the
// graph. Snapshot callback values before another call can reuse the storage.
func discover[S comparable](ctx context.Context, m Model[S], p Plan, l Limits) (Graph, []S, error) {
	if ctx == nil || l.States < 0 || l.Edges < 0 || l.Depth < -1 || l.Timeout < 0 ||
		l.Certificate < 0 || l.Predicates < 0 || l.LiftSteps < 0 {
		return Graph{}, nil, errors.New("invalid discovery context or limits")
	}
	if err := ctx.Err(); err != nil {
		return Graph{}, nil, err
	}
	if err := validModel(m); err != nil {
		return Graph{}, nil, err
	}
	g := Graph{Events: slices.Clone(m.Events)}
	states := []S{m.Initial}
	ids := map[S]int{m.Initial: 0}
	edges := 0
	for from, end, depth := 0, 1, 0; from < len(states); from++ {
		if from == end {
			end, depth = len(states), depth+1
		}
		if err := ctx.Err(); err != nil {
			return Graph{}, nil, err
		}
		s := states[from]
		label := m.Label(s)
		if from != 0 && len(label.Safety) != len(g.Rows[0].Label.Safety) {
			return Graph{}, nil, fmt.Errorf("inconsistent safety schema at state %d", from)
		}
		if from != 0 && len(p.Fields) == 0 && !graphSameFields(label.Observation, g.Rows[0].Label.Observation) {
			return Graph{}, nil, fmt.Errorf("inconsistent observation schema at state %d", from)
		}
		label.Observation = maps.Clone(label.Observation)
		label.Safety = slices.Clone(label.Safety)
		derive := p.Progress != "" && label.Enabled == nil
		if derive {
			label.Enabled = make([]bool, len(g.Events))
		} else {
			label.Enabled = slices.Clone(label.Enabled)
		}
		row := Row{Label: label, Edges: []Edge{}}
		if m.Allowed == nil {
			size := len(g.Events)
			if l.Edges != 0 {
				size = min(size, l.Edges-edges)
			}
			row.Edges = make([]Edge, 0, size)
		}
		for event := range g.Events {
			if err := ctx.Err(); err != nil {
				return Graph{}, nil, err
			}
			if m.Allowed != nil && !m.Allowed(s, event) {
				continue
			}
			if l.Edges != 0 && edges == l.Edges {
				return Graph{}, nil, fmt.Errorf("%w: edge limit", ErrLimit)
			}
			next := m.Step(s, event)
			to, known := ids[next]
			if !known {
				if depth == l.Depth {
					return Graph{}, nil, fmt.Errorf("%w: depth limit", ErrLimit)
				}
				if len(states) == l.States {
					return Graph{}, nil, fmt.Errorf("%w: state limit", ErrLimit)
				}
				to = len(states)
				ids[next] = to
				states = append(states, next)
			}
			e := Edge{Event: event, To: to}
			if m.Output != nil {
				e.TransitionOutput = m.Output(s, event, next)
				e.Marks = slices.Clone(e.Marks)
				if e.Cost != nil {
					cost := *e.Cost
					e.Cost = &cost
				}
			} else {
				e.Taken = p.Progress != ""
			}
			if derive {
				row.Label.Enabled[event] = e.Taken
			}
			row.Edges = append(row.Edges, e)
			edges++
		}
		if err := validRow(row, p, len(g.Events)); err != nil {
			return Graph{}, nil, fmt.Errorf("state %d: %w", from, err)
		}
		g.Rows = append(g.Rows, row)
	}
	if err := ctx.Err(); err != nil {
		return Graph{}, nil, err
	}
	return g, states, nil
}
