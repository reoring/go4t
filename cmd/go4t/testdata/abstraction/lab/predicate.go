package lab

// Each column is one contract test on every state. A missing edge satisfies
// neither an output equality nor a preimage, even for the zero output.
func predicateColumn(g Graph, p Predicate, earlier [][]bool, dst []bool) {
	for i, label := range g.Labels {
		if p.Kind == StateIs {
			dst[i] = label == p.Label
			continue
		}
		edge := g.Edges[i][p.Event]
		switch p.Kind {
		case Allowed:
			dst[i] = edge.To >= 0
		case OutputIs:
			dst[i] = edge.To >= 0 && edge.Output == p.Output && edge.Taken == p.Taken
		case Pre:
			dst[i] = edge.To >= 0 && earlier[p.Child][edge.To]
		}
	}
}

func basis(g Graph) []Predicate {
	n := len(g.Labels)
	if n < 2 {
		return nil
	}
	var tests []Predicate
	var columns [][]bool
	block := make([]int, n)
	count := 1
	children := make([][2]int, n)
	column := make([]bool, n)
	add := func(p Predicate) {
		predicateColumn(g, p, columns, column)
		// Intern (old block, truth) in row order. One scan per candidate,
		// not a scan of all state pairs. Zero means not yet interned.
		clear(children[:count])
		next := 0
		for i, b := range block {
			side := 0
			if column[i] {
				side = 1
			}
			id := &children[b][side]
			if *id == 0 {
				next++
				*id = next
			}
			block[i] = *id - 1
		}
		if next > count {
			count = next
			tests = append(tests, p)
			if count < n {
				columns = append(columns, column)
				column = make([]bool, n)
			}
		}
	}

	seen := make(map[Predicate]bool)
	primitive := func(p Predicate) {
		if count < n && !seen[p] {
			seen[p] = true
			add(p)
		}
	}
	for _, label := range g.Labels {
		primitive(Predicate{Kind: StateIs, Label: label})
	}
	for e := range g.Events {
		if count == n {
			return tests
		}
		add(Predicate{Kind: Allowed, Event: e})
		for _, row := range g.Edges {
			if edge := row[e]; edge.To >= 0 {
				primitive(Predicate{Kind: OutputIs, Event: e, Output: edge.Output, Taken: edge.Taken})
			}
		}
	}
	// The selected columns are also a FIFO of shared suffixes. A skipped
	// test is constant on each block, so its inverse images cannot refine
	// the final partition once all selected inverse images are stable.
	for child := 0; child < len(tests) && count < n; child++ {
		for e := range g.Events {
			add(Predicate{Kind: Pre, Event: e, Child: child})
			if count == n {
				return tests
			}
		}
	}
	return tests
}
