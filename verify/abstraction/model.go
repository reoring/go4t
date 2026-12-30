// Package abstraction builds and independently checks deterministic finite
// quotients. All model callbacks must be pure, terminating and deterministic.
package abstraction

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/reoring/go4t/verify"
	c "github.com/reoring/go4t/verify/conformance"
	"github.com/reoring/go4t/verify/temporal"
)

// Limits are inclusive, zero unlimited except for Depth (-1 unlimited).
// Certificate bounds state/test evaluations, Predicates bounds explanation
// candidates, LiftSteps bounds concrete steps when restoring a lasso.
type Limits struct {
	States      int           `json:"states"`
	Edges       int           `json:"edges"`
	Depth       int           `json:"depth"`
	Timeout     time.Duration `json:"timeout"`
	Certificate int           `json:"certificate"`
	Predicates  int           `json:"predicates"`
	LiftSteps   int           `json:"lift_steps"`
}

// Field is a public observation field. Empty Values denotes Bool.
type Field struct {
	Name   string   `json:"name"`
	Values []string `json:"values,omitempty"`
}

type ExplanationRequest struct {
	Event   string `json:"event"`
	Attempt string `json:"attempt"`
	Reject  string `json:"reject"`
}

// Plan names the selected contracts. Explanatory predicates never split a
// class. A progress plan preserves enabledness and credit for every event.
type Plan struct {
	Name        string               `json:"name,omitempty"`
	Invariants  []string             `json:"invariants,omitempty"`
	Conformance string               `json:"conformance,omitempty"`
	Progress    string               `json:"progress,omitempty"`
	Fields      []Field              `json:"fields,omitempty"`
	Effects     []string             `json:"effects,omitempty"`
	Reads       []string             `json:"reads,omitempty"`
	Cost        bool                 `json:"cost,omitempty"`
	Fairness    temporal.Fairness    `json:"fairness"`
	Candidates  []string             `json:"candidates,omitempty"`
	Predicates  []string             `json:"predicates,omitempty"`
	Explain     []ExplanationRequest `json:"explain,omitempty"`
	Auto        bool                 `json:"auto,omitempty"`
}

type StateLabel struct {
	Observation c.Fields `json:"observation,omitempty"`
	Safety      []bool   `json:"safety,omitempty"`
	Trigger     bool     `json:"trigger"`
	Goal        bool     `json:"goal"`
	Enabled     []bool   `json:"enabled,omitempty"` // event order; derived when nil
}

type TransitionOutput struct {
	Marks []c.Mark `json:"marks,omitempty"`
	Cost  *uint64  `json:"cost,omitempty"`
	Taken bool     `json:"taken"`
}

// Allowed defaults to true. For progress, a nil Output credits every allowed
// event. Otherwise Output owns the credit, including on self-loops.
// Facts returns symbolic Bool/enum values for local diagnostics only.
type Model[S comparable] struct {
	Initial   S
	Events    []string
	Allowed   func(S, int) bool
	Step      func(S, int) S
	Label     func(S) StateLabel
	Output    func(S, int, S) TransitionOutput
	Facts     func(S) c.Fields
	Predicate func(S, string) bool
}

type Edge struct {
	Event int `json:"event"`
	To    int `json:"to"`
	TransitionOutput
}

type Row struct {
	Label StateLabel `json:"label"`
	Edges []Edge     `json:"edges"` // strictly increasing Event, omitted input = refused
}

func (r Row) Edge(event int) (Edge, bool) {
	i, ok := slices.BinarySearchFunc(r.Edges, event, func(e Edge, x int) int { return e.Event - x })
	if !ok {
		return Edge{}, false
	}
	return r.Edges[i], true
}

type Graph struct {
	Events []string `json:"events"`
	Rows   []Row    `json:"rows"` // initial row zero
}

func (g Graph) Transitions() int {
	n := 0
	for _, r := range g.Rows {
		n += len(r.Edges)
	}
	return n
}

func (l StateLabel) Equal(r StateLabel) bool {
	return maps.Equal(l.Observation, r.Observation) && slices.Equal(l.Safety, r.Safety) && l.Trigger == r.Trigger && l.Goal == r.Goal && slices.Equal(l.Enabled, r.Enabled)
}

func (o TransitionOutput) Equal(p TransitionOutput) bool {
	return o.Taken == p.Taken && slices.Equal(o.Marks, p.Marks) && (o.Cost == p.Cost || o.Cost != nil && p.Cost != nil && *o.Cost == *p.Cost)
}

type Predicate struct {
	Kind   string            `json:"kind"` // state, allowed, output, pre
	Label  *StateLabel       `json:"label,omitempty"`
	Event  int               `json:"event"`
	Output *TransitionOutput `json:"output,omitempty"`
	Child  int               `json:"child"` // only pre may refer to a strictly earlier node
}

type Certificate struct {
	ClassOf []int       `json:"class_of"` // detail BFS ID -> first occurrence class ID
	Tests   []Predicate `json:"tests"`
}

type Artifact struct {
	Plan        Plan        `json:"plan"`
	Quotient    Graph       `json:"quotient"`
	Certificate Certificate `json:"certificate"`
}

// A checked value is minted only by Validate. Never expose internal slices.
type CheckedModel struct{ artifact Artifact }

type Contrast struct {
	Verdict verify.Verdict `json:"verdict"`
	Reason  string         `json:"reason,omitempty"`
	Events  []string       `json:"events"`
	Kind    string         `json:"kind,omitempty"`
}

type Validation struct {
	Exactness  verify.Verdict `json:"exactness"`
	Minimality verify.Verdict `json:"minimality,omitempty"`
	Reason     string         `json:"reason,omitempty"`
	Checked    *CheckedModel  `json:"-"`
}

type Counts struct {
	States      int `json:"states"`
	Transitions int `json:"transitions"`
	Classes     int `json:"classes"`
	Edges       int `json:"edges"`
	Tests       int `json:"tests"`
}

type Result struct {
	Verdict verify.Verdict `json:"verdict"`
	Validation
	Counts      Counts           `json:"counts"`
	Artifact    *Artifact        `json:"artifact,omitempty"`
	Diagnostics *Diagnostics     `json:"diagnostics,omitempty"`
	Progress    *temporal.Result `json:"progress,omitempty"`
}

// Request is the data-only protocol used by the compiled private driver.
type Request struct {
	Plan     Plan              `json:"plan"`
	Limits   Limits            `json:"limits"`
	Check    *Artifact         `json:"check,omitempty"`
	Progress *temporal.Options `json:"progress,omitempty"`
}

var ErrLimit = errors.New("abstraction limit")

func failure(err error) verify.Verdict {
	if errors.Is(err, ErrLimit) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return verify.Bounded
	}
	return verify.Unsupported
}
