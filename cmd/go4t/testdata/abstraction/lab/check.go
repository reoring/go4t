package lab

import (
	"fmt"
	"slices"
)

func checkShape(g Graph) error {
	n := len(g.Labels)
	if n == 0 || len(g.Edges) != n {
		return fmt.Errorf("graph has %d labels and %d rows", n, len(g.Edges))
	}
	names := make(map[string]bool, len(g.Events))
	for _, name := range g.Events {
		if name == "" || names[name] {
			return fmt.Errorf("empty or duplicate event %q", name)
		}
		names[name] = true
	}
	for i, row := range g.Edges {
		if len(row) != len(g.Events) {
			return fmt.Errorf("row %d has %d slots for %d events", i, len(row), len(g.Events))
		}
		for e, edge := range row {
			if edge.To >= n || edge.To < 0 && edge != (Edge{To: -1}) {
				return fmt.Errorf("invalid edge at %d/%s: %+v", i, g.Events[e], edge)
			}
		}
	}
	return nil
}

// checkExact uses only the proposed map and quotient, not discovery rows,
// representatives or refinement rounds. It checks safety truth, not safety.
func checkExact(s Source, p Partition) error {
	q := p.Q
	if s.States <= 0 || len(p.Class) != s.States || s.Label == nil || len(s.Events) > 0 && s.Step == nil {
		return fmt.Errorf("incomplete source or class map: %d states, %d entries", s.States, len(p.Class))
	}
	if !slices.Equal(s.Events, q.Events) {
		return fmt.Errorf("event alphabet or order differs: %v vs %v", s.Events, q.Events)
	}
	if err := checkShape(q); err != nil {
		return err
	}
	// First occurrence numbering also fixes the initial image at zero.
	next := 0
	for i, k := range p.Class {
		if k < 0 || k > next || k >= len(q.Labels) {
			return fmt.Errorf("invalid class %d for detail %d (next class %d)", k, i, next)
		}
		if k == next {
			next++
		}
	}
	if next != len(q.Labels) {
		return fmt.Errorf("class image covers %d of %d quotient states", next, len(q.Labels))
	}

	seen := make([]bool, s.States)
	seen[0] = true
	queue := make([]int, 1, s.States)
	for head := 0; head < len(queue); head++ {
		i := queue[head]
		k := p.Class[i]
		if want := s.Label(i); q.Labels[k] != want {
			return fmt.Errorf("label at detail %d/class %d: got %+v, want %+v", i, k, q.Labels[k], want)
		}
		for e, name := range s.Events {
			want := s.Step(i, e)
			if to := want.To; to >= 0 {
				if to >= s.States {
					return fmt.Errorf("source successor %d outside model at %d/%s", to, i, name)
				}
				if !seen[to] {
					seen[to] = true
					queue = append(queue, to)
				}
				want.To = p.Class[to]
			}
			if got := q.Edges[k][e]; got != want {
				return fmt.Errorf("edge at detail %d/class %d/%s: got %+v, want %+v", i, k, name, got, want)
			}
		}
	}
	if len(queue) != s.States {
		return fmt.Errorf("reached %d of %d source states", len(queue), s.States)
	}
	return nil
}

// checkPairs marks the least set of distinguishable unordered pairs. Seed
// only observable differences; distinct destination IDs alone prove nothing.
func checkPairs(g Graph) error {
	if err := checkShape(g); err != nil {
		return err
	}
	type pair struct{ lo, hi int }
	n := len(g.Labels)
	index := func(lo, hi int) int { return hi*(hi-1)/2 + lo }
	marked := make([]bool, n*(n-1)/2)
	queue := make([]pair, 0, len(marked))
	mark := func(a, b int) {
		if a > b {
			a, b = b, a
		}
		k := index(a, b)
		if !marked[k] {
			marked[k] = true
			queue = append(queue, pair{a, b})
		}
	}
	for hi, label := range g.Labels {
		for lo := range hi {
			if g.Labels[lo] != label {
				mark(lo, hi)
				continue
			}
			for e, x := range g.Edges[lo] {
				y := g.Edges[hi][e]
				if (x.To < 0) != (y.To < 0) || x.Output != y.Output || x.Taken != y.Taken {
					mark(lo, hi)
					break
				}
			}
		}
	}
	if len(queue) == len(marked) {
		return nil
	}

	// For a fixed event, preimages of distinct states are disjoint. Each
	// predecessor pair is considered at most once per event, even on cycles.
	pred := make([][][]int, len(g.Events))
	for e := range g.Events {
		pred[e] = make([][]int, n)
		for from, row := range g.Edges {
			if to := row[e].To; to >= 0 {
				pred[e][to] = append(pred[e][to], from)
			}
		}
	}
	for head := 0; head < len(queue); head++ {
		p := queue[head]
		for _, rev := range pred {
			for _, a := range rev[p.lo] {
				for _, b := range rev[p.hi] {
					mark(a, b)
				}
			}
		}
		if len(queue) == len(marked) {
			return nil
		}
	}
	for hi := range g.Labels {
		for lo := range hi {
			if !marked[index(lo, hi)] {
				return fmt.Errorf("indistinguishable states %d and %d", lo, hi)
			}
		}
	}
	return nil
}

func checkNode(p Predicate, i, events int) error {
	shape := Predicate{Kind: p.Kind}
	switch p.Kind {
	case StateIs:
		shape.Label = p.Label
	case Allowed, OutputIs, Pre:
		if p.Event < 0 || p.Event >= events {
			return fmt.Errorf("predicate %d: invalid event %d", i, p.Event)
		}
		shape.Event = p.Event
		if p.Kind == OutputIs {
			shape.Output, shape.Taken = p.Output, p.Taken
		}
		if p.Kind == Pre {
			if p.Child < 0 || p.Child >= i {
				return fmt.Errorf("predicate %d: child %d is not an earlier test", i, p.Child)
			}
			shape.Child = p.Child
		}
	default:
		return fmt.Errorf("predicate %d: unknown kind %d", i, p.Kind)
	}
	if p != shape {
		return fmt.Errorf("predicate %d: extraneous fields for kind %d", i, p.Kind)
	}
	return nil
}

// checkBasis evaluates every column over all states before a later test can
// pull it back. No claimed truth vectors or partition IDs enter evaluation.
func checkBasis(g Graph, tests []Predicate) error {
	if err := checkShape(g); err != nil {
		return err
	}
	width := (len(tests) + 7) / 8
	bits := make([]byte, len(g.Labels)*width)
	for i, p := range tests {
		if err := checkNode(p, i, len(g.Events)); err != nil {
			return err
		}
		for s, label := range g.Labels {
			var holds bool
			switch p.Kind {
			case StateIs:
				holds = label == p.Label
			case Allowed:
				holds = g.Edges[s][p.Event].To >= 0
			case OutputIs:
				x := g.Edges[s][p.Event]
				holds = x.To >= 0 && x.Output == p.Output && x.Taken == p.Taken
			case Pre:
				to := g.Edges[s][p.Event].To
				holds = to >= 0 && bits[to*width+p.Child/8]&(1<<(p.Child%8)) != 0
			}
			if holds {
				bits[s*width+i/8] |= 1 << (i % 8)
			}
		}
	}
	seen := make(map[string]int, len(g.Labels))
	for s := range g.Labels {
		key := string(bits[s*width : (s+1)*width])
		if other, ok := seen[key]; ok {
			return fmt.Errorf("identical predicate vectors for states %d and %d", other, s)
		}
		seen[key] = s
	}
	return nil
}
