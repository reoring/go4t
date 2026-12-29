package temporal

import (
	"context"
	"fmt"
	"slices"
)

// In a finite total graph every vertex reaches a bottom SCC. There every
// enabled action has an internal credit, and a closed walk can visit every
// edge. Checking the premises once therefore covers even strong fairness for
// all actions, independently of the selected subset or the trigger.
func fairCoverage(ctx context.Context, g graph, _ fairness) (initial, all bool, err error) {
	if err := ctx.Err(); err != nil {
		return false, false, err
	}
	if len(g) == 0 {
		return false, false, fmt.Errorf("%w: missing initial state", errInvalid)
	}
	for v := range g {
		if len(g[v].edges) == 0 {
			return false, false, fmt.Errorf("%w: no continuation at state %d", errInvalid, v)
		}
		var possible uint64
		for _, e := range g[v].edges {
			if err := ctx.Err(); err != nil {
				return false, false, err
			}
			if e.to < 0 || e.to >= len(g) {
				return false, false, fmt.Errorf("%w: edge outside graph at state %d", errInvalid, v)
			}
			possible |= e.taken
		}
		if possible != g[v].enabled {
			return false, false, fmt.Errorf("%w: inconsistent enabledness at state %d", errInvalid, v)
		}
	}
	return true, true, nil
}

// fairCycle searches all of keep. Restriction can remove credits but must
// never change enabledness or manufacture a terminal loop.
func fairCycle(ctx context.Context, g graph, keep []bool, f fairness) (*cycle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(keep) != len(g) {
		return nil, fmt.Errorf("%w: wrong induced graph size", errInvalid)
	}
	s := fairSCCs{marks: make([]fairMark, len(g))}
	for v, ok := range keep {
		s.marks[v].live = ok
	}
	retry := false
	for {
		component, err := s.next(ctx, g)
		if err != nil {
			return nil, err
		}
		if component == nil {
			if !retry {
				return nil, nil
			}
			// Splitting can lose credits. Reuse the DFS storage; each
			// surviving component has lost at least one strong action.
			for i := range s.marks {
				s.marks[i].index = 0
			}
			s.root, s.index, retry = 0, 0, false
			continue
		}

		always := f.weak
		var sometimes, taken uint64
		cyclic := false
		for _, v := range component {
			always &= g[v].enabled
			sometimes |= f.strong & g[v].enabled
			for _, e := range g[v].edges {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				if s.marks[e.to].member {
					cyclic = true
					taken |= e.taken
				}
			}
		}
		// Missing continuous credit rules out every subcycle. A missing
		// strong credit rules out only walks visiting an enabling state.
		viable := cyclic && always&^taken == 0
		missing := sometimes &^ taken
		if viable && missing == 0 {
			return fairWalk(ctx, g, component, s.marks, f.weak, sometimes)
		}
		for _, v := range component {
			m := &s.marks[v]
			m.member = false
			m.live = viable && g[v].enabled&missing == 0
			retry = retry || m.live
		}
	}
}

type fairMark struct {
	index, low            int
	live, stacked, member bool
}

type fairFrame struct{ v, next, base int }

type fairSCCs struct {
	marks       []fairMark
	stack       []int
	dfs         []fairFrame
	root, index int
}

func (s *fairSCCs) push(v int) {
	s.index++
	m := &s.marks[v]
	m.index, m.low, m.stacked = s.index, s.index, true
	s.dfs = append(s.dfs, fairFrame{v: v, base: len(s.stack)})
	s.stack = append(s.stack, v)
}

// Iterative Tarjan in vertex and edge order. Only popped components can be
// pruned, so pruning cannot affect low links in the rest of the pass. The
// returned slice aliases stack storage until the next call.
func (s *fairSCCs) next(ctx context.Context, g graph) ([]int, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(s.dfs) == 0 {
			if s.root == len(g) {
				return nil, nil
			}
			v := s.root
			s.root++
			if s.marks[v].live && s.marks[v].index == 0 {
				s.push(v)
			}
			continue
		}
		last := len(s.dfs) - 1
		top := &s.dfs[last]
		m := &s.marks[top.v]
		if top.next < len(g[top.v].edges) {
			w := g[top.v].edges[top.next].to
			top.next++
			n := &s.marks[w]
			if !n.live {
				continue
			}
			if n.index == 0 {
				s.push(w)
			} else if n.stacked {
				m.low = min(m.low, n.index)
			}
			continue
		}

		s.dfs = s.dfs[:last]
		if last > 0 {
			parent := &s.marks[s.dfs[last-1].v]
			parent.low = min(parent.low, m.low)
		}
		if m.low != m.index {
			continue
		}
		component := s.stack[top.base:]
		s.stack = s.stack[:top.base]
		for _, v := range component {
			s.marks[v].stacked = false
			s.marks[v].member = true
		}
		return component, nil
	}
}

// Select an internal edge for each outstanding obligation (at least one
// edge overall). Shortest connectors cannot add a new strong obligation:
// strong includes every such action enabled anywhere in this component.
func fairWalk(ctx context.Context, g graph, component []int, marks []fairMark, weak, strong uint64) (*cycle, error) {
	type predecessor struct{ from, event, visit int }
	var parent []predecessor
	var queue []int
	var visit int
	var walk cycle
	here := -1
	connect := func(to int) error {
		if here == to {
			return nil
		}
		if parent == nil {
			parent = make([]predecessor, len(g))
		}
		visit++
		parent[here].visit = visit
		queue = append(queue[:0], here)
		for head := 0; head < len(queue); head++ {
			v := queue[head]
			for _, e := range g[v].edges {
				if err := ctx.Err(); err != nil {
					return err
				}
				if !marks[e.to].member || parent[e.to].visit == visit {
					continue
				}
				parent[e.to] = predecessor{v, e.event, visit}
				if e.to == to {
					base := len(walk.events)
					for to != here {
						walk.events = append(walk.events, parent[to].event)
						to = parent[to].from
					}
					slices.Reverse(walk.events[base:])
					return nil
				}
				queue = append(queue, e.to)
			}
		}
		return fmt.Errorf("temporal: no connector within fair component from %d to %d", here, to)
	}

	need := weak | strong
	for _, v := range component {
		for _, e := range g[v].edges {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !marks[e.to].member {
				continue
			}
			// Either endpoint can witness that a weak action is disabled.
			covers := e.taken | weak&^(g[v].enabled&g[e.to].enabled)
			if need != 0 && need&covers == 0 {
				continue
			}
			if here < 0 {
				walk.at = v
			} else if err := connect(v); err != nil {
				return nil, err
			}
			walk.events = append(walk.events, e.event)
			here = e.to
			need &^= covers
			if need == 0 {
				if err := connect(walk.at); err != nil {
					return nil, err
				}
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				return &walk, nil
			}
		}
	}
	return nil, fmt.Errorf("temporal: fair component lacks witnesses for %#x", need)
}
