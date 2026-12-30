// Package symbolic searches finite predicate abstractions. Its results are
// candidates, never proof verdicts. Bit zero always means !target.
package symbolic

import (
	"context"
	"errors"
	"time"
)

// Limits are cumulative across refinement rounds, including failed trials.
// Only Refinements and Queries may be zero (disable that kind of work).
type Limits struct {
	States      int           `json:"states"`
	Edges       int           `json:"edges"`
	Predicates  int           `json:"predicates"`
	Candidates  int           `json:"candidates"`
	Refinements int           `json:"refinements"`
	Steps       int           `json:"steps"`
	Queries     int           `json:"queries"`
	Proofs      int           `json:"proofs"`
	Timeout     time.Duration `json:"timeout_ns"`
}

func DefaultLimits() Limits {
	return Limits{States: 100000, Edges: 2000000, Predicates: 16, Candidates: 4096, Refinements: 32, Steps: 100000, Queries: 2048, Proofs: 256, Timeout: 30 * time.Second}
}

var ErrLimit = errors.New("symbolic budget exhausted")

// Value has no bits outside Known. Unspecified coordinates are free.
type Cube struct {
	Known uint64 `json:"known"`
	Value uint64 `json:"value"`
}

func (c Cube) Contains(word uint64) bool { return word&c.Known == c.Value }

// Graph stores only reachable blocks. Row i is aligned with Blocks[i];
// Rows[i][e] lists successor bit vectors, NOT indices. Initial is Blocks[0].
type Graph struct {
	Width  int          `json:"width"`
	Blocks []uint64     `json:"blocks"`
	Rows   [][][]uint64 `json:"rows"`
}

type Trace struct {
	Blocks []uint64 `json:"blocks"`
	Events []int    `json:"events"`
}

// Nil Trace means a closed, safe *candidate* graph. When stopped on Bad,
// the final graph can be partial and must not be used as a closed region.
type Search struct {
	Graph Graph
	Trace *Trace
}

type Post func(ctx context.Context, from uint64, event int) ([]Cube, error)

type Work struct {
	Limits     Limits `json:"limits"`
	States     int    `json:"states"`
	Edges      int    `json:"edges"`
	Steps      int    `json:"concrete_steps"`
	Queries    int    `json:"smt_queries"`
	Proofs     int    `json:"proof_attempts"`
	Candidates int    `json:"candidates"`
}

// Region denotes target(s) AND the negation of each forbidden cube. A
// candidate can generalize the reached set; check it on the detail model.
type Region struct {
	Forbidden []Cube `json:"forbidden"`
}
