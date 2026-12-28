// Package verify describes the scope of a verification run. The engines do
// not share an evaluator; a witness must be checked against executable code.
package verify

import "time"

type Verdict string

const (
	Proved         Verdict = "PROVED"
	Exhaustive     Verdict = "EXHAUSTIVE"
	Bounded        Verdict = "BOUNDED"
	Tested         Verdict = "TESTED"
	Counterexample Verdict = "COUNTEREXAMPLE"
	Unknown        Verdict = "UNKNOWN"
	Unsupported    Verdict = "UNSUPPORTED"
)

// Success excludes bounded checks and individual replays, even when they
// observed no difference.
func (v Verdict) Success() bool { return v == Proved || v == Exhaustive }

// Report carries concrete inputs or an ordered event path, never sampled proof.
type Report struct {
	Verdict Verdict  `json:"verdict"`
	Reason  string   `json:"reason,omitempty"`
	Checked uint64   `json:"checked"`
	Inputs  []any    `json:"inputs,omitempty"`
	Want    any      `json:"want,omitempty"`
	Got     any      `json:"got,omitempty"`
	Events  []string `json:"events,omitempty"`
}

// Domain applies to the generated function's arguments. Variants maps a
// mirror type name to its enum values or one zero struct per sum constructor.
type Domain struct {
	Ints     []int64
	Strings  []string
	Variants map[string][]any
	Limit    uint64
}

type Limits struct {
	States  int
	Depth   int // negative means unlimited; zero checks only the initial state
	Timeout time.Duration
}

// Formula is the solver boundary. Inputs are x0, x1, ... in positional order;
// each sort is Bool or (_ BitVec 64). Difference is one SMT-LIB Boolean term.
type Formula struct {
	Sorts      []string
	Difference string
}
