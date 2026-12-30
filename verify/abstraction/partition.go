package abstraction

import (
	"context"
	"encoding/binary"
	"slices"
)

// Start with everything observable without inspecting a successor. Sparse
// event indices distinguish refusals from silent loops. Lengths, presence
// bits and full-width varints make the key unambiguous even for arbitrary
// symbolic strings and for a zero ceiling versus an absent ceiling.
func partitionObservations(ctx context.Context, g Graph, class []int) (int, error) {
	ids := make(map[string]int)
	var names []string
	var key []byte
	number := func(n int) { key = binary.AppendUvarint(key, uint64(n)) }
	text := func(s string) {
		number(len(s))
		key = append(key, s...)
	}
	bit := func(v bool) {
		if v {
			key = append(key, 1)
		} else {
			key = append(key, 0)
		}
	}
	bits := func(v []bool) {
		number(len(v))
		for _, b := range v {
			bit(b)
		}
	}
	for i, r := range g.Rows {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		key = key[:0]
		names = names[:0]
		for name := range r.Label.Observation {
			names = append(names, name)
		}
		slices.Sort(names)
		number(len(names))
		for _, name := range names {
			text(name)
			text(r.Label.Observation[name])
		}
		bits(r.Label.Safety)
		bit(r.Label.Trigger)
		bit(r.Label.Goal)
		bits(r.Label.Enabled)
		for _, e := range r.Edges {
			number(e.Event)
			bit(e.Taken)
			bit(e.Cost != nil)
			if e.Cost != nil {
				key = binary.AppendUvarint(key, *e.Cost)
			}
			number(len(e.Marks))
			for _, m := range e.Marks {
				text(m.Kind)
				text(m.Name)
				text(m.Target)
				text(m.Stage)
				text(m.Value)
			}
		}
		id, seen := ids[string(key)]
		if !seen {
			id = len(ids)
			ids[string(key)] = id
		}
		class[i] = id
	}
	return len(ids), nil
}

// The initial partition fixes each row's input domain, marks and label.
// Further rounds need only its old class and the ordered successor classes.
// Read exclusively from the frozen old partition until the round is complete.
func refine(ctx context.Context, g Graph) (Graph, []int, error) {
	class := make([]int, len(g.Rows))
	n, err := partitionObservations(ctx, g, class)
	if err != nil {
		return Graph{}, nil, err
	}
	if n > 1 && n < len(class) {
		next := make([]int, len(class))
		ids := make(map[string]int, n)
		var key []byte
		for n < len(class) {
			clear(ids)
			for i, row := range g.Rows {
				if err := ctx.Err(); err != nil {
					return Graph{}, nil, err
				}
				key = binary.AppendUvarint(key[:0], uint64(class[i]))
				for _, e := range row.Edges {
					key = binary.AppendUvarint(key, uint64(class[e.To]))
				}
				id, seen := ids[string(key)]
				if !seen {
					id = len(ids)
					ids[string(key)] = id
				}
				next[i] = id
			}
			if len(ids) == n {
				break
			}
			n = len(ids)
			class, next = next, class
		}
	}
	// Every round numbers by first occurrence; no renumbering is needed.
	if n == len(class) {
		return g, class, nil
	}
	q := Graph{Events: g.Events, Rows: make([]Row, 0, n)}
	for i, id := range class {
		if err := ctx.Err(); err != nil {
			return Graph{}, nil, err
		}
		if id != len(q.Rows) {
			continue
		}
		row := g.Rows[i]
		row.Edges = slices.Clone(row.Edges)
		for j, e := range row.Edges {
			row.Edges[j].To = class[e.To]
		}
		q.Rows = append(q.Rows, row)
	}
	if err := ctx.Err(); err != nil {
		return Graph{}, nil, err
	}
	return q, class, nil
}
