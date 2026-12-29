package temporal

import (
	"context"
	"fmt"
)

// evaluate checks the concrete event before projecting credit onto the
// tracked actions. A disallowed event has no successor and cannot be enabled.
func evaluate[S comparable](m Model[S], s S, i int) (next S, allowed, credited bool, err error) {
	if i < 0 || i >= len(m.Names) {
		err = fmt.Errorf("%w: invalid event index %d", errInvalid, i)
		return
	}
	allowed = m.Allowed == nil || m.Allowed(s, i)
	if allowed {
		next = m.Step(s, i)
		credited = m.Taken == nil || m.Taken(s, i, next)
	}
	if m.Enabled != nil && m.Enabled(s, i) != credited {
		err = fmt.Errorf("%w: inconsistent enabledness for event %q (allowed=%t, credited=%t)", errInvalid, m.Names[i], allowed, credited)
	}
	return
}

// build assigns IDs on discovery. Even on a bound, every retained edge has
// a destination in g, and the counts include only admitted states and edges.
func build[S comparable](ctx context.Context, m Model[S], a actions, opts Options) (graph, uint64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, fmt.Errorf("%w: %w", errLimit, err)
	}
	states := []S{m.Initial}
	ids := map[S]int{m.Initial: 0}
	g := graph{{}}
	var count uint64
	for at, end, depth := 0, 1, 0; at < len(states); at++ {
		if at == end {
			end, depth = len(states), depth+1
		}
		s := states[at]
		g[at].trigger, g[at].goal = m.Trigger(s), m.Goal(s)
		if err := ctx.Err(); err != nil {
			return g, count, fmt.Errorf("%w: %w", errLimit, err)
		}
		if m.Allowed == nil {
			size := len(m.Names)
			if opts.Edges > 0 {
				size = min(size, opts.Edges-int(count))
			}
			g[at].edges = make([]edge, 0, size)
		}
		for i := range m.Names {
			next, allowed, credited, err := evaluate(m, s, i)
			if err != nil {
				return g, count, fmt.Errorf("%w at state %d", err, at)
			}
			if err := ctx.Err(); err != nil {
				return g, count, fmt.Errorf("%w: %w", errLimit, err)
			}
			if !allowed {
				continue
			}
			if opts.Edges > 0 && count == uint64(opts.Edges) {
				return g, count, fmt.Errorf("%w: edge limit", errLimit)
			}
			to, known := ids[next]
			if !known {
				// At the depth frontier, edges to known states still close
				// the graph. Only a genuinely new state exceeds the bound.
				if depth == opts.Depth {
					return g, count, fmt.Errorf("%w: depth limit", errLimit)
				}
				if len(g) == opts.States {
					return g, count, fmt.Errorf("%w: state limit", errLimit)
				}
				to = len(g)
				ids[next] = to
				states = append(states, next)
				g = append(g, node{})
			}
			var taken uint64
			if credited && len(a.bits) != 0 {
				taken = a.bits[i]
			}
			g[at].enabled |= taken
			g[at].edges = append(g[at].edges, edge{event: i, to: to, taken: taken})
			count++
		}
		if len(g[at].edges) == 0 {
			if opts.Edges > 0 && count == uint64(opts.Edges) {
				return g, count, fmt.Errorf("%w: edge limit", errLimit)
			}
			g[at].edges = []edge{{event: terminalEvent, to: at}}
			count++
		}
	}
	return g, count, nil
}
