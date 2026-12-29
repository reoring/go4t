// Package temporal checks finite-state response properties. A completed
// search is exhaustive for the supplied graph, never a deductive proof.
package temporal

import (
	"errors"
	"time"

	"github.com/reoring/go4t/verify"
)

// Event indices are positions in Names. Nil Allowed admits every event.
// A nil Taken credits every allowed occurrence. If Enabled is non-nil it
// must agree with the existence of a credited edge for that event.
type Model[S comparable] struct {
	Initial          S
	Names            []string
	Step             func(S, int) S
	Trigger, Goal    func(S) bool
	Allowed, Enabled func(S, int) bool
	Taken            func(S, int, S) bool
}

const Terminal = "@terminal"

// Fairness lists source event names, not generated Go spellings.
type Fairness struct {
	Weak   []string `json:"weak,omitempty"`
	Strong []string `json:"strong,omitempty"`
}

type Options struct {
	States     int           `json:"states"`
	Depth      int           `json:"depth"`
	Edges      int           `json:"edges"`
	Timeout    time.Duration `json:"timeout"`
	Fairness   Fairness      `json:"fairness"`
	Candidates []string      `json:"candidates,omitempty"`
	Suggest    bool          `json:"suggest,omitempty"`
	Replay     *Lasso        `json:"replay,omitempty"`
}

// PendingFrom counts prefix transitions. Prefix may be empty; Loop may not.
type Lasso struct {
	Prefix      []string `json:"prefix"`
	Loop        []string `json:"loop"`
	PendingFrom int      `json:"pending_from"`
}

type Analysis struct {
	Action  string `json:"action"`
	Enabled string `json:"enabled"` // never, intermittent, continuous
	Taken   int    `json:"taken"`
}

type Witness struct {
	Lasso
	Kind     string     `json:"kind"` // DEADLOCK or LIVELOCK
	Analysis []Analysis `json:"analysis,omitempty"`
}

type Weakening struct {
	Action  string  `json:"action"`
	To      string  `json:"to"` // none or weak
	Witness Witness `json:"witness"`
}

type Suggestion struct {
	Verdict    verify.Verdict `json:"verdict"`
	Reason     string         `json:"reason,omitempty"`
	Fairness   Fairness       `json:"fairness"`
	Queries    int            `json:"queries"`
	Minimal    bool           `json:"pointwise_minimal,omitempty"`
	Weakened   []Weakening    `json:"weakened,omitempty"`
	Impossible *Witness       `json:"impossible,omitempty"`
}

type Coverage struct {
	FairExecution    bool `json:"fair_execution"`
	Trigger          bool `json:"trigger_reachable"`
	FairContinuation bool `json:"fair_continuation"`
}

type Result struct {
	Verdict     verify.Verdict `json:"verdict"`
	Reason      string         `json:"reason,omitempty"`
	Checked     uint64         `json:"checked"`
	Transitions uint64         `json:"transitions"`
	Fairness    Fairness       `json:"fairness"`
	Coverage    *Coverage      `json:"coverage,omitempty"`
	Witness     *Witness       `json:"witness,omitempty"`
	Suggestion  *Suggestion    `json:"suggestion,omitempty"`
}

// At most 64 fairness candidates, not 64 input events. Masks use the
// order of actions.names. Only internal edges earn credit on a cycle.
type actions struct {
	names []string
	bits  []uint64 // event index -> candidate bit, zero if not tracked
}
type edge struct {
	event, to int
	taken     uint64
}
type node struct {
	trigger, goal bool
	enabled       uint64
	edges         []edge
}
type graph []node // BFS order, all reachable, 0 is initial
const terminalEvent = -1

type fairness struct{ weak, strong uint64 }
type cycle struct {
	at     int
	events []int
}
type oracle func(fairness) (*Witness, error)

var errLimit = errors.New("temporal exploration limit")
var errInvalid = errors.New("invalid temporal model")

func bit(i int) uint64 { return uint64(1) << i }

func (a actions) labels(f fairness) Fairness {
	var out Fairness
	for i, name := range a.names {
		if f.weak&bit(i) != 0 {
			out.Weak = append(out.Weak, name)
		}
		if f.strong&bit(i) != 0 {
			out.Strong = append(out.Strong, name)
		}
	}
	return out
}
