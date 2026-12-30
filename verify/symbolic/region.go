package symbolic

import (
	"context"
	"fmt"
	"math/bits"
	"slices"
)

// A closed domain has a complete row for every block, including Bad. An
// individual event may be disabled (an empty list of destinations). Only
// ClosedSafe needs the inverse relation; Regions requires safety up front.
func regionGraph(ctx context.Context, g Graph, safeOnly bool) ([][]int, error) {
	if ctx == nil {
		return nil, fmt.Errorf("missing region context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if g.Width < 1 || g.Width > 64 || len(g.Blocks) == 0 || len(g.Rows) != len(g.Blocks) || len(g.Rows[0]) == 0 {
		return nil, fmt.Errorf("invalid region graph dimensions")
	}
	index := make(map[uint64]int, len(g.Blocks))
	for i, word := range g.Blocks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, exists := index[word]; exists || word>>g.Width != 0 || len(g.Rows[i]) != len(g.Rows[0]) {
			return nil, fmt.Errorf("invalid region block or row %d", i)
		}
		if safeOnly && word&1 != 0 {
			return nil, fmt.Errorf("unsafe region block %d", i)
		}
		index[word] = i
	}
	var pred [][]int
	if !safeOnly {
		pred = make([][]int, len(g.Blocks))
	}
	for from, row := range g.Rows {
		for event, dest := range row {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			for j, word := range dest {
				if j%1024 == 1023 {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
				}
				to, ok := index[word]
				if !ok {
					return nil, fmt.Errorf("open region graph at block %d event %d", from, event)
				}
				if pred != nil && (len(pred[to]) == 0 || pred[to][len(pred[to])-1] != from) {
					pred[to] = append(pred[to], from)
				}
			}
		}
	}
	return pred, nil
}

// ClosedSafe returns the greatest safe successor-closed subset of the given
// domain, in input order. Even one possible edge to a lost block loses its
// source. This is not a claim about transitions outside the supplied graph.
func ClosedSafe(ctx context.Context, g Graph) ([]uint64, error) {
	pred, err := regionGraph(ctx, g, false)
	if err != nil {
		return nil, err
	}
	lost := make([]bool, len(g.Blocks))
	var queue []int
	for i, word := range g.Blocks {
		if word&1 != 0 {
			lost[i] = true
			queue = append(queue, i)
		}
	}
	for head := 0; head < len(queue); head++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for _, from := range pred[queue[head]] {
			if !lost[from] {
				lost[from] = true
				queue = append(queue, from)
			}
		}
	}
	kept := make([]uint64, 0, len(g.Blocks)-len(queue))
	for i, word := range g.Blocks {
		if !lost[i] {
			kept = append(kept, word)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return kept, nil
}

// Bound the generated conjunction and the family of alternatives separately.
// The caller charges actual proof attempts, not candidate construction.
const (
	maxRegionClauses = 4096
	maxRegionTrials  = 32
)

// regionComplement builds an exact CNF without enumerating absent words.
// Under path, forbid the opposite of each constant coordinate once. Only
// split on varying bits: both children have witnesses, so there are at most
// len(words)-1 splits and at most 63 levels. The partition is private.
func regionComplement(ctx context.Context, words []uint64, mask uint64, path Cube, out *[]Cube) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var varying uint64
	for _, word := range words {
		varying |= word ^ words[0]
	}
	for fixed := mask &^ varying; fixed != 0; fixed &= fixed - 1 {
		if len(*out) == maxRegionClauses {
			return fmt.Errorf("%w: region clauses", ErrLimit)
		}
		bit := fixed & -fixed
		*out = append(*out, Cube{Known: path.Known | bit, Value: path.Value | bit&^words[0]})
	}
	mask &= varying
	if uint64(len(words)) == uint64(1)<<bits.OnesCount64(mask) {
		return nil // all combinations of remaining coordinates are present
	}
	if path.Known == 0 {
		words = slices.Clone(words)
	}
	bit := mask & -mask
	mid := 0
	for i, word := range words {
		if word&bit == 0 {
			words[mid], words[i] = word, words[mid]
			mid++
		}
	}
	path.Known |= bit
	if err := regionComplement(ctx, words[:mid], mask&^bit, path, out); err != nil {
		return err
	}
	path.Value |= bit
	return regionComplement(ctx, words[mid:], mask&^bit, path, out)
}

// Removing a literal enlarges the exclusion. It preserves the exact cover
// only when no reached word would be removed. Keep this scan for small CNFs.
func shrinkRegion(ctx context.Context, words []uint64, clauses []Cube) ([]Cube, error) {
	out := clauses[:0]
	for _, c := range clauses {
	bitsLeft:
		for rest := c.Known; rest != 0; rest &= rest - 1 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			bit := rest & -rest
			trial := Cube{Known: c.Known &^ bit, Value: c.Value &^ bit}
			for _, word := range words {
				if trial.Contains(word) {
					continue bitsLeft
				}
			}
			c = trial
		}
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out, nil
}

// A missing pair can overconstrain an implication. Try guarding it by an
// independent coordinate: both values must occur on each one-bit neighbor
// of the pair. Each polarity admits a different previously absent sibling.
func regionGuards(words []uint64, pair Cube) uint64 {
	guards := ^pair.Known
	for rest := pair.Known; rest != 0; rest &= rest - 1 {
		neighbor := pair.Value ^ (rest & -rest)
		var one, zero uint64
		for _, word := range words {
			if word&pair.Known == neighbor {
				one |= word
				zero |= ^word
			}
		}
		guards &= one & zero
	}
	return guards
}

// Regions proposes small strengthenings of target first and the exact
// reached-set pullback last. Generalizations admit unvisited words whose
// transitions are unknown here; every result needs an independent proof.
func Regions(ctx context.Context, g Graph, w *Work) ([]Region, error) {
	if _, err := regionGraph(ctx, g, true); err != nil {
		return nil, err
	}
	if w == nil {
		return nil, fmt.Errorf("missing region work")
	}
	if w.Proofs < 0 || w.Proofs >= w.Limits.Proofs {
		return nil, fmt.Errorf("%w: region proofs", ErrLimit)
	}
	limit := min(maxRegionTrials, w.Limits.Proofs-w.Proofs)
	mask := (^uint64(0) >> (64 - g.Width)) &^ 1 // target already excludes Bad
	var exact []Cube
	if err := regionComplement(ctx, g.Blocks, mask, Cube{}, &exact); err != nil {
		return nil, err
	}
	if len(exact) <= maxRegionTrials {
		var err error
		exact, err = shrinkRegion(ctx, g.Blocks, exact)
		if err != nil {
			return nil, err
		}
	}
	var result []Region
	add := func(c Cube) {
		if len(result) >= limit-1 || len(exact) == 1 && c == exact[0] {
			return
		}
		for _, r := range result {
			if r.Forbidden[0] == c {
				return
			}
		}
		result = append(result, Region{Forbidden: []Cube{c}})
	}
	// Try short relations before independent constants or long paths. Keep
	// one slot for exact even if there are many independent guards.
	for _, relations := range []bool{true, false} {
		for _, c := range exact {
			if len(result) >= limit-1 {
				break
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			n := bits.OnesCount64(c.Known)
			if (n == 2 || n == 3) != relations {
				continue
			}
			if n == 2 {
				for guards := regionGuards(g.Blocks, c); guards != 0 && len(result) < limit-1; guards &= guards - 1 {
					bit := guards & -guards
					add(Cube{Known: c.Known | bit, Value: c.Value})
					add(Cube{Known: c.Known | bit, Value: c.Value | bit})
				}
			}
			add(c)
		}
	}
	// Also try removing a single extraneous clause when several may be
	// needed together. Do not enumerate the powerset of exclusions.
	if len(exact) >= 3 && len(exact) <= maxRegionTrials {
		for i := range exact {
			if len(result) >= limit-1 {
				break
			}
			result = append(result, Region{Forbidden: slices.Concat(exact[:i], exact[i+1:])})
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return append(result, Region{Forbidden: exact}), nil
}
