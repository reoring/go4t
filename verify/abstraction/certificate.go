package abstraction

import (
	"context"
	"errors"
	"fmt"
	"math"
)

// certificateCapacity bounds the number of complete columns without ever
// multiplying untrusted dimensions. The replay and the producer both index
// earlier columns by sparse edge destinations.
func certificateCapacity(ctx context.Context, g Graph, l Limits) (int, error) {
	if ctx == nil || l.Depth < -1 || l.Timeout < 0 || l.States < 0 || l.Edges < 0 || l.Certificate < 0 || l.Predicates < 0 || l.LiftSteps < 0 {
		return 0, errors.New("invalid abstraction context or limits")
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	n := len(g.Rows)
	if n == 0 {
		return 0, errors.New("empty quotient")
	}
	if l.States > 0 && n > l.States {
		return 0, fmt.Errorf("%w: quotient states", ErrLimit)
	}
	remaining := l.Edges
	for s, row := range g.Rows {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if l.Edges > 0 {
			if len(row.Edges) > remaining {
				return 0, fmt.Errorf("%w: quotient edges", ErrLimit)
			}
			remaining -= len(row.Edges)
		}
		prev := -1
		for _, edge := range row.Edges {
			if edge.Event <= prev || edge.Event >= len(g.Events) || edge.To < 0 || edge.To >= n {
				return 0, fmt.Errorf("invalid quotient edge at class %d, event %d", s, edge.Event)
			}
			prev = edge.Event
		}
	}
	cells := l.Certificate
	if cells == 0 {
		cells = math.MaxInt
	}
	return cells / n, nil
}

// certificateSplitter compares two rows still in one block. The first pass
// compares immediate observations; subsequent passes compare inverse images
// of one selected suffix. Only the first pass can encounter differing domains.
func certificateSplitter(a, b *Row, child int, suffix []bool) Predicate {
	if child >= 0 {
		for k, edge := range a.Edges {
			if suffix[edge.To] != suffix[b.Edges[k].To] {
				return Predicate{Kind: "pre", Event: edge.Event, Child: child}
			}
		}
		return Predicate{}
	}
	if !a.Label.Equal(b.Label) {
		return Predicate{Kind: "state", Label: &a.Label}
	}
	for k := range a.Edges {
		x := &a.Edges[k]
		if k == len(b.Edges) {
			return Predicate{Kind: "allowed", Event: x.Event}
		}
		y := &b.Edges[k]
		if x.Event != y.Event {
			return Predicate{Kind: "allowed", Event: min(x.Event, y.Event)}
		}
		if !x.TransitionOutput.Equal(y.TransitionOutput) {
			return Predicate{Kind: "output", Event: x.Event, Output: &x.TransitionOutput}
		}
	}
	if len(a.Edges) < len(b.Edges) {
		return Predicate{Kind: "allowed", Event: b.Edges[len(a.Edges)].Event}
	}
	return Predicate{}
}

func basis(ctx context.Context, g Graph, l Limits) ([]Predicate, error) {
	capacity, err := certificateCapacity(ctx, g, l)
	if err != nil {
		return nil, err
	}
	n := len(g.Rows)
	if n == 1 {
		return nil, ctx.Err()
	}
	if capacity == 0 {
		return nil, fmt.Errorf("%w: certificate cells", ErrLimit)
	}
	var tests []Predicate
	var columns [][]bool
	rep, other := make([]int, n), make([]int, n)
	blocks := 1
	// Compare each row to the first row of its block. Earlier rows of the
	// block already agree on this pass, so one separating test suffices to
	// make this row the first of its new block. Never materialize a column
	// that doesn't split: at most n-1 tests, each charged n cells.
	for child := -1; child < len(tests); child++ {
		var suffix []bool
		if child >= 0 {
			suffix = columns[child]
			columns[child] = nil
		}
		for s := range g.Rows {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if rep[s] == s {
				continue
			}
			p := certificateSplitter(&g.Rows[rep[s]], &g.Rows[s], child, suffix)
			if p.Kind == "" {
				continue
			}
			if len(tests) >= capacity {
				return nil, fmt.Errorf("%w: certificate cells", ErrLimit)
			}
			column := make([]bool, n)
			clear(other)
			for i, r := range g.Rows {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				if p.Kind == "state" {
					column[i] = r.Label.Equal(*p.Label)
				} else if e, ok := r.Edge(p.Event); ok {
					switch p.Kind {
					case "allowed":
						column[i] = true
					case "output":
						column[i] = e.TransitionOutput.Equal(*p.Output)
					case "pre":
						column[i] = suffix[e.To]
					}
				}
				b := rep[i]
				if column[i] != column[b] {
					if other[b] == 0 { // the first row can never switch sides
						other[b] = i
						blocks++
					}
					rep[i] = other[b]
				}
			}
			tests = append(tests, p)
			if blocks == n {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				return tests, nil
			}
			columns = append(columns, column)
		}
	}
	// Every remaining block agrees immediately and on all selected tests
	// after every allowed event, hence is closed under future observations.
	return nil, fmt.Errorf("certificate separates only %d of %d classes", blocks, n)
}

func certificateNode(p Predicate, i, events int) error {
	shape := Predicate{Kind: p.Kind}
	switch p.Kind {
	case "state":
		if p.Label == nil {
			return fmt.Errorf("predicate %d: missing state label", i)
		}
		shape.Label = p.Label
	case "allowed", "output", "pre":
		if p.Event < 0 || p.Event >= events {
			return fmt.Errorf("predicate %d: invalid event %d", i, p.Event)
		}
		shape.Event = p.Event
		if p.Kind == "output" {
			if p.Output == nil {
				return fmt.Errorf("predicate %d: missing output", i)
			}
			shape.Output = p.Output
		}
		if p.Kind == "pre" {
			if p.Child < 0 || p.Child >= i {
				return fmt.Errorf("predicate %d: child %d is not an earlier test", i, p.Child)
			}
			shape.Child = p.Child
		}
	default:
		return fmt.Errorf("predicate %d: unknown kind %q", i, p.Kind)
	}
	if p != shape {
		return fmt.Errorf("predicate %d: extraneous fields for %s", i, p.Kind)
	}
	return nil
}

type certificateBits []byte

func (b certificateBits) has(cell int) bool {
	return b[cell/8]&(1<<(cell%8)) != 0
}

// Evaluate submitted syntax bottom-up, independent of the generator. The
// packed store contains one bit per (test, class), not claimed signatures.
func certificateValues(ctx context.Context, g Graph, tests []Predicate, l Limits) (certificateBits, error) {
	capacity, err := certificateCapacity(ctx, g, l)
	if err != nil {
		return nil, err
	}
	if len(tests) > capacity {
		return nil, fmt.Errorf("%w: certificate cells", ErrLimit)
	}
	for i, p := range tests {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := certificateNode(p, i, len(g.Events)); err != nil {
			return nil, err
		}
	}
	n := len(g.Rows)
	cells := n * len(tests)
	if cells == 0 {
		return nil, nil
	}
	values := make(certificateBits, 1+(cells-1)/8)
	for i, p := range tests {
		matched := false
		for s, row := range g.Rows {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			var yes bool
			switch p.Kind {
			case "state":
				yes = row.Label.Equal(*p.Label)
			case "allowed":
				_, yes = row.Edge(p.Event)
			case "output":
				e, ok := row.Edge(p.Event)
				yes = ok && e.TransitionOutput.Equal(*p.Output)
			case "pre":
				e, ok := row.Edge(p.Event)
				yes = ok && values.has(p.Child*n+e.To)
			}
			if yes {
				matched = true
				cell := i*n + s
				values[cell/8] |= 1 << (cell % 8)
			}
		}
		if !matched && (p.Kind == "state" || p.Kind == "output") {
			return nil, fmt.Errorf("predicate %d: unobserved %s constant", i, p.Kind)
		}
	}
	return values, nil
}

func checkBasis(ctx context.Context, g Graph, tests []Predicate, l Limits) error {
	values, err := certificateValues(ctx, g, tests, l)
	if err != nil {
		return err
	}
	// Intern equal prefixes by (old ID, next bit). This verifies injectivity
	// in linear time in the cell count, without storing a second truth table.
	n := len(g.Rows)
	if n == 1 {
		return ctx.Err()
	}
	if len(tests) == 0 {
		return fmt.Errorf("missing separating predicates for %d classes", n)
	}
	ids := make([]int, n)
	children := make([][2]int, n)
	count := 1
	for i := range tests {
		if count == n {
			break // all syntax and constants were checked above
		}
		clear(children[:count])
		count = 0
		for s, old := range ids {
			if err := ctx.Err(); err != nil {
				return err
			}
			side := 0
			if values.has(i*n + s) {
				side = 1
			}
			id := &children[old][side]
			if *id == 0 {
				count++
				*id = count
			}
			ids[s] = *id - 1
		}
	}
	if count != n {
		return fmt.Errorf("identical predicate results: %d distinctions for %d classes", count, n)
	}
	return ctx.Err()
}
