package observation

import (
	"errors"
	"fmt"
	"math"
	"slices"
)

// Suggestion lists inclusion-minimal sets of fact names in lexical order,
// not preference order. A bounded search returns no partial alternatives.
type Suggestion struct {
	Alternatives [][]string `json:"alternatives"`
	Work         int        `json:"work"`
	Bounded      bool       `json:"bounded"`
}

// Suggest experimentally separates observed contrasts using known pre-state
// Boolean facts. A missing fact is unknown, not false. No contrasts need the
// empty set; an unexplained contrast yields no alternatives. Each inspected
// left fact, candidate set, extension and dominance test costs one budget
// unit. Nonpositive budgets allow no work. The search can be exponential.
// Suggestions neither change the model nor establish safety on unseen inputs.
func Suggest(contrasts []Pair, budget int) Suggestion {
	var out Suggestion
	spend := func() bool {
		if out.Work >= budget {
			out.Bounded = true
			return false
		}
		out.Work++
		return true
	}
	sets := [][]string{{}}
	for _, pair := range contrasts {
		var delta []string
		for name, left := range pair.Left {
			if !spend() {
				return out
			}
			if right, known := pair.Right[name]; known && left != right {
				delta = append(delta, name)
			}
		}
		if len(delta) == 0 {
			return out
		}
		slices.Sort(delta)
		var keep, misses [][]string
		for _, set := range sets {
			if !spend() {
				return out
			}
			if slices.ContainsFunc(set, func(name string) bool {
				_, hit := slices.BinarySearch(delta, name)
				return hit
			}) {
				keep = append(keep, set)
			} else {
				misses = append(misses, set)
			}
		}
		// Each miss needs one member of delta. No two extensions can
		// contain one another: deleting delta would make the old misses
		// comparable. Only retained sets can dominate an extension.
		sets = keep
		for _, set := range misses {
		facts:
			for _, extra := range delta {
				if !spend() {
					return out
				}
				for _, smaller := range keep {
					if !spend() {
						return out
					}
					if !slices.ContainsFunc(smaller, func(name string) bool {
						return name != extra && !slices.Contains(set, name)
					}) {
						continue facts
					}
				}
				sets = append(sets, append(slices.Clip(set), extra))
			}
		}
	}
	for _, set := range sets {
		slices.Sort(set)
	}
	slices.SortFunc(sets, slices.Compare[[]string])
	out.Alternatives = sets
	return out
}

// Separate prices all inclusion-minimal alternatives. A proper superset
// cannot improve a nonnegative total and loses on cardinality on a tie.
// Each priced field costs one additional work unit. No partial optimum is
// returned on a cutoff, missing cost or overflow. An empty input needs no
// fields; an unexplained pair has no cover. Costs are supplied by the caller,
// not estimates of actual runtime or a justification for removing reads.
func Separate(pairs []Pair, costs map[string]uint64, budget int) (Result, error) {
	if budget < 0 {
		return Result{}, errors.New("negative separation budget")
	}
	suggestions := Suggest(pairs, budget)
	result := Result{Work: suggestions.Work, Bounded: suggestions.Bounded}
	for _, set := range suggestions.Alternatives {
		var total uint64
		for _, name := range set {
			if result.Work == budget {
				return Result{Work: result.Work, Bounded: true}, nil
			}
			result.Work++
			price, ok := costs[name]
			if !ok || name == "" {
				return Result{Work: result.Work}, fmt.Errorf("missing or invalid cost for field %q", name)
			}
			if price > math.MaxUint64-total {
				return Result{Work: result.Work}, errors.New("separation cost overflow")
			}
			total += price
		}
		// Suggest already sorted alternatives lexically, so keep the first tie.
		if !result.Complete || total < result.Cost || total == result.Cost && len(set) < len(result.Fields) {
			result.Fields, result.Cost, result.Complete = set, total, true
		}
	}
	return result, nil
}
