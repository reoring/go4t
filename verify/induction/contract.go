// Package induction selects auxiliary predicates for a Boolean transition
// system. Its finite observations are diagnostics, never a proof verdict.
package induction

import (
	"fmt"
	"strings"

	"github.com/reoring/go4t/verify"
)

const (
	MaxCandidates = 256
	MaxPairs      = 1_000_000
)

// A Candidate is either an existing predicate or a positive Horn template.
// Field and function names are resolved source names, never executable text.
type Candidate struct {
	ID       string   `json:"id"`
	Function string   `json:"function,omitempty"`
	If       []string `json:"if,omitempty"`
	Then     string   `json:"then,omitempty"`
}

// Expression renders the candidate on a simple, capture-free source binder.
func (c Candidate) Expression(binder string) string {
	if c.Function != "" {
		return c.Function + "(" + binder + ")"
	}
	var b strings.Builder
	b.WriteByte('(')
	for _, f := range c.If {
		fmt.Fprintf(&b, "!%s.%s || ", binder, f)
	}
	fmt.Fprintf(&b, "%s.%s)", binder, c.Then)
	return b.String()
}

type State map[string]bool

type StepWitness struct {
	Before State  `json:"before"`
	Event  string `json:"event"`
	After  State  `json:"after"`
	Failed string `json:"failed"`
}

type Removal struct {
	ID      string       `json:"id"`
	Round   int          `json:"round"`
	Reason  string       `json:"reason"`
	Witness *StepWitness `json:"witness,omitempty"`
}

// Selection is the output of a bounded search, not an assertion of validity.
// A nonempty Bound or Problem prevents use as a completed selection.
type Selection struct {
	Kept    []string     `json:"kept,omitempty"`
	Dropped []Removal    `json:"dropped,omitempty"`
	Rounds  int          `json:"rounds"`
	Pairs   uint64       `json:"pairs"`
	Initial State        `json:"unsafe_initial,omitempty"`
	Witness *StepWitness `json:"induction,omitempty"`
	Bound   string       `json:"bound,omitempty"`
	Problem string       `json:"problem,omitempty"`
}

// Observation carries a separate search from the original initial state.
// A counterexample in Reachability must be independently replayed first.
type Observation struct {
	Selection
	Reachability *verify.Report `json:"reachability,omitempty"`
}

// Model binds typed generated functions once. MakeState receives reusable
// field bits in declaration order. Describe returns a fresh source-name map.
type Model[S comparable, E comparable] struct {
	Initial    func() S
	Step       func(S, E) S
	Safe       func(S) bool
	Target     string
	Events     []E
	EventNames []string
	Width      int
	MakeState  func([]bool) S
	Describe   func(S) State
	IDs        []string
	Predicates []func(S) bool
}
