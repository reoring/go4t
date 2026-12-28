package synth

import (
	"math/bits"
	"slices"
	"strconv"

	"github.com/reoring/go4t/ast"
)

const (
	maxCutMasks      = 64
	maxVectorEntries = 1 << 20
)

type cutProposal struct {
	mask int
	a, b int // assignments on each side, before adding the derived bit
}

func (p cutProposal) size() int { return p.a + 2*p.b }

// Syntax only proposes partitions. Guards have already been resolved against
// the law's own record binder by Analyze. In particular, the call on that
// binder and a field copied on the right are not constant-outcome guards.
func cutProposals(t *Table, fields map[string]int, support, size int) ([]cutProposal, error) {
	if size <= 8 {
		return nil, nil // even a two-plus-one split costs 4 + 2*2 entries
	}
	seen := make([]bool, len(t.Results))
	propose := func(mask int) {
		mask &= support
		seen[mask], seen[support^mask] = true, true
	}
	var prefix int
	for i := range t.Axes {
		prefix |= 1 << i
		propose(prefix)
	}
	outcomes := make(map[string]int)
	for _, decl := range t.File.Decls {
		law, ok := decl.(*ast.LawDecl)
		if !ok || t.obligations[law.Name] {
			continue
		}
		// Expanded when clauses are outermost first. Include every enclosing
		// path, not just the final conjunction at each leaf.
		clauses := law.RequiresClauses
		if len(clauses) == 0 {
			clauses = []ast.Expr{law.Requires}
		}
		var path int
		for _, clause := range clauses {
			if err := guards(clause, func(atom ast.Expr, _ bool) error {
				field, ok := atom.(*ast.Field)
				if !ok || fields[field.Name] == 0 {
					return analysisError(atom, "UNKNOWN: internal error: unresolved planning guard")
				}
				path |= fields[field.Name]
				return nil
			}); err != nil {
				return nil, err
			}
			propose(path)
		}
		switch value := law.RHS.(type) {
		case *ast.BoolLit:
			outcomes[strconv.FormatBool(value.Value)] |= path
		case *ast.Ident:
			outcomes[value.Name] |= path
		case *ast.Field:
			// The solved table, not a literal name, determines this result.
		default:
			return nil, analysisError(law, "UNKNOWN: internal error: unresolved planning result")
		}
	}
	for _, mask := range outcomes {
		propose(mask)
	}
	var proposals []cutProposal
	for mask, proposed := range seen {
		if !proposed || mask == 0 || mask == support {
			continue
		}
		a := 1 << bits.OnesCount(uint(mask))
		p := cutProposal{mask: mask, a: a, b: size / a}
		if p.size() < size {
			proposals = append(proposals, p)
		}
	}
	slices.SortFunc(proposals, func(x, y cutProposal) int {
		if x.size() != y.size() {
			return x.size() - y.size()
		}
		return x.mask - y.mask
	})
	return proposals, nil
}

type decisionCost struct {
	nodes, depth int
}

// Score the same equal-suffix elision as emitter.decision, without allocating
// an AST per proposal. Count every printed occurrence, including both arms.
func treeCost(rows []string, fieldNodes int) decisionCost {
	if len(rows) == 1 {
		return decisionCost{nodes: 1}
	}
	low, high := rows[:len(rows)/2], rows[len(rows)/2:]
	l := treeCost(low, fieldNodes)
	if slices.Equal(low, high) {
		return l
	}
	r := treeCost(high, fieldNodes)
	return decisionCost{nodes: fieldNodes + l.nodes + r.nodes, depth: 1 + max(l.depth, r.depth)}
}

type cutChoice struct {
	mask     int
	selector []string
	residual [2][]string
	decisionCost
}

// Each precharged proposal reads at most a*b entries. Keep just the best
// tables and a reusable workspace (one more vector than the two witnesses).
func bestCut(t *Table, kept int, proposals []cutProposal, fieldNodes, wireNodes int) cutChoice {
	var best cutChoice
	var work, saved []string
	for _, p := range proposals {
		width := p.size() + p.b
		work = slices.Grow(work[:0], width)[:width]
		a := rowMask(t.Axes, p.mask)
		cut, ok := factorCut(t.Results, p, a, kept&^a, work)
		if !ok {
			continue
		}
		g := treeCost(cut.selector, fieldNodes)
		left := treeCost(cut.residual[0], fieldNodes)
		right := treeCost(cut.residual[1], fieldNodes)
		cut.nodes = wireNodes + g.nodes + left.nodes + right.nodes
		// A deepest selector split has two different Bool leaves, so both
		// downstream choices are reachable at that depth.
		cut.depth = g.depth + 1 + max(left.depth, right.depth)
		// Remaining ties go to the earlier proposal (table size, then mask).
		if best.mask == 0 || cut.nodes < best.nodes || cut.nodes == best.nodes && cut.depth < best.depth {
			best = cut
			saved, work = work, saved
		}
	}
	return best
}

// Walk the submasks of each original stride mask in increasing order. The
// increment (x-mask)&mask carries through just the selected positions. This
// keeps dropped fields false and allows interleaved upstream/residual axes.
func factorCut(rows []string, p cutProposal, upper, rest int, work []string) (cutChoice, bool) {
	cut := cutChoice{mask: p.mask, selector: work[:p.a]}
	work = work[p.a:]
	var a, distinct int
	for i := range cut.selector {
		vector := work[:p.b]
		b := 0
		for j := range vector {
			vector[j] = rows[a|b]
			b = (b - rest) & rest
		}
		k := 0
		for k < distinct && !slices.Equal(vector, cut.residual[k]) {
			k++
		}
		if k == distinct {
			if distinct == 2 {
				return cutChoice{}, false
			}
			cut.residual[k] = vector
			distinct++
			work = work[p.b:]
		}
		// The first vector necessarily belongs to the all-false assignment.
		cut.selector[i] = strconv.FormatBool(k == 1)
		a = (a - upper) & upper
	}
	return cut, distinct == 2
}
