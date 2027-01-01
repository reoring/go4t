package scalarsynth

import (
	"context"
	"math"
	"slices"
)

type grammar struct {
	leaves, guards []*expr
}

// Grammar order is part of selection: arguments precede zero and pairwise
// sums, and comparisons of the original arguments precede derived tests.
func language(c contract) grammar {
	var terms []*expr
	for i := range c.args {
		terms = append(terms, &expr{Op: "field", Type: "Int", N: int64(i)})
	}
	args := terms
	zero := &expr{Op: "const", Type: "Int"}
	terms = append(terms, zero)
	for i, a := range args {
		for _, b := range args[i+1:] {
			terms = append(terms, &expr{Op: "+", Type: "Int", A: a, B: b})
		}
	}
	var g grammar
	if c.result == "bool" {
		g.leaves = []*expr{{Op: "const", Type: "Bool"}, {Op: "const", Type: "Bool", N: 1}}
	} else {
		g.leaves = terms
		for _, a := range args {
			g.leaves = append(g.leaves, &expr{Op: "-", Type: "Int", A: zero, B: a})
		}
		for _, n := range []int64{math.MinInt64, math.MaxInt64} {
			g.leaves = append(g.leaves, &expr{Op: "const", Type: "Int", N: n})
		}
	}
	for i, a := range terms {
		for _, b := range terms[:i] {
			g.guards = append(g.guards, &expr{Op: "<", Type: "Bool", A: a, B: b},
				&expr{Op: "<", Type: "Bool", A: b, B: a})
		}
	}
	return g
}

// Count every subtree visit, including the root of every assignment of
// paired outputs. Share the bound across all counterexample refinements.
const MaxTreeVisits = 1 << 20

type fitBudget struct {
	ctx       context.Context
	remaining int
}

// One bit per input. For a given assignment of allowed outputs, the row
// subset and remaining depth completely determine the best subtree.
func (g grammar) tree(n, depth int, fits, cuts []uint64, budget *fitBudget) (*expr, error) {
	type key struct {
		set  uint64
		left int
	}
	memo := map[key]*expr{}
	var visit func(uint64, int) (*expr, error)
	visit = func(set uint64, left int) (result *expr, err error) {
		if err := budget.ctx.Err(); err != nil {
			return nil, failure("selection", "UNKNOWN", "search: %w", err)
		}
		if budget.remaining == 0 {
			return nil, failure("selection", "BOUNDED", "reached %d decision tree visits", MaxTreeVisits)
		}
		budget.remaining--
		k := key{set, left}
		if e, ok := memo[k]; ok {
			return e, nil
		}
		defer func() { memo[k] = result }()
		for i, m := range fits {
			if set&^m == 0 {
				return g.leaves[i], nil
			}
		}
		if left == 0 {
			return nil, nil
		}
		for i, cut := range cuts {
			yes, no := set&cut, set&^cut
			if yes == 0 || no == 0 {
				continue
			}
			a, err := visit(yes, left-1)
			if err != nil {
				return nil, err
			}
			if a == nil {
				continue
			}
			b, err := visit(no, left-1)
			if err != nil {
				return nil, err
			}
			if b != nil {
				return &expr{Op: "ite", Type: a.Type, A: g.guards[i], B: a, C: b}, nil
			}
		}
		return nil, nil
	}
	for d := 0; d <= depth; d++ {
		if e, err := visit((uint64(1)<<n)-1, d); err != nil || e != nil {
			return e, err
		}
	}
	return nil, nil
}

// A counterexample constrains the set of legal leaf values, not a particular
// output chosen by Z3. With swap, consecutive rows are a single orbit.
type choiceRow struct {
	args, allowed []int64
}

func (g grammar) fitChoices(rows []choiceRow, swap bool, depth int, budget *fitBudget) (*expr, error) {
	fits := make([]uint64, len(g.leaves))
	allow := func(row int, values []int64) {
		bit := uint64(1) << row
		for i, leaf := range g.leaves {
			fits[i] &^= bit
			if slices.Contains(values, leaf.Value(rows[row].args)) {
				fits[i] |= bit
			}
		}
	}
	cuts := make([]uint64, len(g.guards))
	for i, row := range rows {
		allow(i, row.allowed)
		for j, guard := range g.guards {
			if guard.Value(row.args) != 0 {
				cuts[j] |= 1 << i
			}
		}
	}
	var best *expr
	var visit func() error
	visit = func() error {
		e, err := g.tree(len(rows), depth, fits, cuts, budget)
		// The unconstrained optimum bounds every more restricted search.
		if err != nil || e == nil || best != nil && !g.earlier(e, best) {
			return err
		}
		if swap {
			for i := 0; i < len(rows); i += 2 {
				if e.Value(rows[i].args) == e.Value(rows[i+1].args) {
					continue
				}
				// Split only a pair the tree actually disagreed on. Try every
				// common answer, narrowing just these two bits of each leaf.
				values := rows[i].allowed
				for j := range values {
					allow(i, values[j:j+1])
					allow(i+1, values[j:j+1])
					if err := visit(); err != nil {
						return err
					}
				}
				allow(i, values)
				allow(i+1, values)
				return nil
			}
		}
		best = e
		return nil
	}
	if err := visit(); err != nil {
		return nil, err
	}
	return best, nil
}

// The same order as tree: minimum depth, then preorder in grammar order.
// Neither the order of counterexamples nor the order of splits breaks ties.
func (g grammar) earlier(a, b *expr) bool {
	var height func(*expr) int
	height = func(e *expr) int {
		if e.Op != "ite" {
			return 0
		}
		return 1 + max(height(e.B), height(e.C))
	}
	if h, k := height(a), height(b); h != k {
		return h < k
	}
	var compare func(*expr, *expr) int
	compare = func(a, b *expr) int {
		if a.Op != "ite" || b.Op != "ite" {
			if a.Op == "ite" {
				return 1
			}
			if b.Op == "ite" {
				return -1
			}
			return slices.Index(g.leaves, a) - slices.Index(g.leaves, b)
		}
		if a.A != b.A {
			return slices.Index(g.guards, a.A) - slices.Index(g.guards, b.A)
		}
		if d := compare(a.B, b.B); d != 0 {
			return d
		}
		return compare(a.C, b.C)
	}
	return compare(a, b) < 0
}
