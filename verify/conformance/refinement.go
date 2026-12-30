package conformance

import "github.com/reoring/go4t/verify"

// Refinement compares two deterministic, finitely representable transition
// systems. Project returns the actual abstract state (not just its display
// projection). Expand maps each enabled detail input to zero or more abstract
// events before executing it. Both systems use the same symbolic checkpoints.
type Refinement[D, A comparable] struct {
	Detail       Model[D]
	Abstract     Model[A]
	Project      func(D) A
	Expand       func(A, int) []int
	SafeDetail   func(D) bool
	SafeAbstract func(A) bool
}

type RefinementResult struct {
	Verdict     verify.Verdict `json:"verdict"`
	Reason      string         `json:"reason,omitempty"`
	States      int            `json:"states"`
	Projections int            `json:"projections"`
	Transitions int            `json:"transitions"`
	Stutters    int            `json:"stutters"`
	Groups      int            `json:"groups"`
	Path        *[]string      `json:"path,omitempty"`
	Difference  Difference     `json:"difference"`
}
