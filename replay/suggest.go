package replay

import "slices"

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
func Suggest(contrasts []Contrast, budget int) Suggestion {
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
		for name, left := range pair.BeforeLeft {
			if !spend() {
				return out
			}
			if right, known := pair.BeforeRight[name]; known && left != right {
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
