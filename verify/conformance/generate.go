package conformance

import (
	"context"
	"maps"
	"math"
	"reflect"
	"slices"

	"github.com/reoring/go4t/verify"
)

// Generate explores a deterministic model in event order and replays every
// emitted trace from reset. Callbacks must be pure and terminating. Depth
// limits shortest state discovery, not transitions back to known states.
// No incomplete or inconsistent search returns a usable suite.
func Generate[S comparable](ctx context.Context, m Model[S], id Identity, limits Limits) Generation {
	if ctx == nil || limits.States < 0 || limits.Edges < 0 || limits.Depth < -1 || limits.Steps < 0 || limits.Timeout < 0 {
		return Generation{Verdict: verify.Unsupported, Reason: "invalid generation context or limits"}
	}
	if limits.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limits.Timeout)
		defer cancel()
	}
	interrupted := Generation{Verdict: verify.Bounded, Reason: "generation canceled or timed out"}
	if ctx.Err() != nil {
		return interrupted
	}
	if !validState[S]() || m.Step == nil || m.Observe == nil || !validIdentity(id) {
		return Generation{Verdict: verify.Unsupported, Reason: "expected value state, step, observation and immutable identity"}
	}
	index := eventIndex(m.Events)
	if index == nil {
		return Generation{Verdict: verify.Unsupported, Reason: "missing, invalid or duplicate event label"}
	}
	s := &Suite{Version: 1, Identity: id, Alphabet: slices.Clone(m.Events)}
	states := []S{m.Initial}
	ids := map[S]int{m.Initial: 0}

	// Charge each trace before allocating any paths. In particular a long
	// chain needs only linear storage, even if a later bound cuts the search.
	steps := limits.Steps
	if steps == 0 {
		steps = math.MaxInt
	}
	stepLimit := Generation{Verdict: verify.Bounded, Reason: "trace step limit"}
	reserve := func(n int) bool {
		if n > steps-s.Counts.Steps {
			return false
		}
		s.Counts.Steps += n
		s.Counts.Traces++
		return true
	}
	for from, end, depth := 0, 1, 0; from < len(states); from++ {
		if from == end {
			end, depth = len(states), depth+1
		}
		if ctx.Err() != nil {
			return interrupted
		}
		state := states[from]
		fields := m.Observe(state)
		schema := fields
		if from != 0 {
			schema = s.Rows[0].State
		}
		if !validProjection(fields, schema) {
			return Generation{Verdict: verify.Unsupported, Reason: "empty or inconsistent observation schema"}
		}
		row := Row{State: maps.Clone(fields), Edges: []Edge{}}
		for event := range s.Alphabet {
			if ctx.Err() != nil {
				return interrupted
			}
			if m.Allowed != nil && !m.Allowed(state, event) {
				continue
			}
			if limits.Edges > 0 && s.Counts.Transitions == limits.Edges {
				return Generation{Verdict: verify.Bounded, Reason: "edge limit"}
			}
			// Every distinct edge costs at least one emitted step, even
			// on an open chain with no trace endpoints yet.
			if s.Counts.Transitions == steps {
				return stepLimit
			}
			next := m.Step(state, event)
			to, known := ids[next]
			if !known {
				if depth == limits.Depth {
					return Generation{Verdict: verify.Bounded, Reason: "depth limit"}
				}
				if len(states) == limits.States {
					return Generation{Verdict: verify.Bounded, Reason: "state limit"}
				}
				to = len(states)
				ids[next] = to
				states = append(states, next)
			} else if !reserve(depth + 1) {
				return stepLimit
			}
			edge := Edge{Event: event, To: to}
			if m.Checkpoints != nil {
				marks, cost := m.Checkpoints(state, event, next)
				if !validMarks(marks) {
					return Generation{Verdict: verify.Unsupported, Reason: "invalid model checkpoint"}
				}
				edge.Marks = slices.Clone(marks)
				if cost != nil {
					n := *cost
					edge.Cost = &n
				}
			}
			row.Edges = append(row.Edges, edge)
			s.Counts.Transitions++
			if to == from {
				s.Counts.SelfLoops++
			}
		}
		if len(row.Edges) == 0 && !reserve(depth) {
			return stepLimit
		}
		s.Rows = append(s.Rows, row)
	}
	s.Counts.States = len(states)
	if ctx.Err() != nil {
		return interrupted
	}

	// Disabled inputs cannot appear in the replay. Recheck those exclusions
	// separately so even an isolated reset must reproduce its denominator.
	if m.Allowed != nil {
		for from, row := range s.Rows {
			if len(row.Edges) == len(s.Alphabet) {
				continue
			}
			i := 0
			for event := range s.Alphabet {
				if i < len(row.Edges) && row.Edges[i].Event == event {
					i++
					continue
				}
				if ctx.Err() != nil {
					return interrupted
				}
				if m.Allowed(states[from], event) {
					return Generation{Verdict: verify.Unknown, Reason: "disabled model event changed on replay"}
				}
			}
		}
	}
	s.Paths = make([][]string, s.Counts.Traces)
	err := s.cover(func(i int, parents []access, end access) bool {
		if ctx.Err() != nil {
			return false
		}
		path := make([]string, end.depth)
		for end.depth > 0 {
			path[end.depth-1] = s.Alphabet[end.event]
			end = parents[end.from]
		}
		s.Paths[i] = path
		return replayTrace(ctx, m, s, states, index, path)
	})
	if ctx.Err() != nil {
		return interrupted
	}
	if err != nil {
		return Generation{Verdict: verify.Unknown, Reason: "model transition cover failed replay"}
	}
	s.Digest = s.digest()
	if ctx.Err() != nil {
		return interrupted
	}
	return Generation{Verdict: verify.Exhaustive, Suite: s}
}

// Check concrete identity as well as the projection: two distinct states may
// have identical observations. Model costs must reproduce exactly, not merely
// fit the ceiling used for comparisons with an implementation.
func replayTrace[S comparable](ctx context.Context, m Model[S], s *Suite, states []S, index map[string]int, path []string) bool {
	state, from := m.Initial, 0
	if !maps.Equal(m.Observe(state), s.Rows[0].State) {
		return false
	}
	for _, label := range path {
		event, ok := index[label]
		if !ok || ctx.Err() != nil || m.Allowed != nil && !m.Allowed(state, event) {
			return false
		}
		edges := s.Rows[from].Edges
		i, ok := slices.BinarySearchFunc(edges, event, func(e Edge, id int) int { return e.Event - id })
		if !ok {
			return false
		}
		edge := edges[i]
		next := m.Step(state, event)
		if next != states[edge.To] {
			return false
		}
		if m.Checkpoints != nil {
			marks, cost := m.Checkpoints(state, event, next)
			if !slices.Equal(marks, edge.Marks) || (cost == nil) != (edge.Cost == nil) || cost != nil && *cost != *edge.Cost {
				return false
			}
		}
		if !maps.Equal(m.Observe(next), s.Rows[edge.To].State) {
			return false
		}
		state, from = next, edge.To
	}
	return true
}

// Comparable also admits reference identity, interface keys and NaNs.
func validState[S comparable]() bool { return valueState(reflect.TypeFor[S]()) }

func valueState(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.String:
		return true
	case reflect.Array:
		return valueState(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if !valueState(t.Field(i).Type) {
				return false
			}
		}
		return true
	}
	return false
}
