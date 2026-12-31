package replay

import "github.com/reoring/go4t/verify/observation"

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
	return Suggestion(observation.Suggest(observationPairs(contrasts), budget))
}

// Separate prices the named facts collected by Distinguish or Refine. Use
// the original in-memory contrasts: private facts are absent in public JSON.
func Separate(contrasts []Contrast, costs map[string]uint64, budget int) (observation.Result, error) {
	return observation.Separate(observationPairs(contrasts), costs, budget)
}

func observationPairs(contrasts []Contrast) []observation.Pair {
	pairs := make([]observation.Pair, len(contrasts))
	for i, c := range contrasts {
		pairs[i] = observation.Pair{Left: c.BeforeLeft, Right: c.BeforeRight}
	}
	return pairs
}
