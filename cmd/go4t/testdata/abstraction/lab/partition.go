package lab

import "slices"

func partitionID[K comparable](ids map[K]int, key K) int {
	if id, ok := ids[key]; ok {
		return id
	}
	id := len(ids)
	ids[key] = id
	return id
}

func partitionEdge(class []int, e Edge) Edge {
	if e.To >= 0 {
		e.To = class[e.To]
	}
	return e
}

func refine(g Graph) Partition {
	p := Partition{Class: make([]int, len(g.Labels))}
	labels := make(map[Label]int)
	for i, label := range g.Labels {
		p.Class[i] = partitionID(labels, label)
	}

	// Intern ordered row prefixes one column at a time. The initial prefix
	// is the old block, so blocks can only split. Only the prefixes change
	// within a round; every edge target uses the same frozen partition.
	n := len(labels)
	if n < len(p.Class) && len(g.Events) > 0 {
		type signature struct {
			prefix int
			edge   Edge
		}
		ids := make(map[signature]int, len(p.Class))
		next := make([]int, len(p.Class))
		for n < len(p.Class) {
			prefixes := p.Class
			for j := range g.Events {
				clear(ids)
				for i, prefix := range prefixes {
					next[i] = partitionID(ids, signature{prefix, partitionEdge(p.Class, g.Edges[i][j])})
				}
				prefixes = next
			}
			if len(ids) == n {
				break
			}
			n = len(ids)
			p.Class, next = next, p.Class
			p.Rounds++
		}
	}

	// First-occurrence numbering lets us emit exactly the first row of each
	// block in order, including the initial state at index zero.
	p.Q = Graph{Events: slices.Clone(g.Events), Labels: make([]Label, 0, n), Edges: make([][]Edge, 0, n)}
	for i, id := range p.Class {
		if id != len(p.Q.Labels) {
			continue
		}
		row := make([]Edge, len(g.Events))
		for j, e := range g.Edges[i] {
			row[j] = partitionEdge(p.Class, e)
		}
		p.Q.Labels = append(p.Q.Labels, g.Labels[i])
		p.Q.Edges = append(p.Q.Edges, row)
	}
	return p
}
