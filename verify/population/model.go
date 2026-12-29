// Package population executes finite diagnostics for a homogeneous population.
// It has no authority to issue a proof verdict.
package population

import "github.com/reoring/go4t/verify"

// Values are ordinals: false/true = 0/1, enum in source order, Bool record
// field i at bit i. Actors are positions; equal local values remain distinct.
type Model struct {
	SharedCount, WorkerCount     int
	InitialShared, InitialWorker int
	Events                       []string
	Step                         func(g, a, event int) (int, int)
	Global                       func(g int) bool
	Local                        func(g, a int) bool
	Pair                         func(g, a, b int) bool
	Effect                       func(g, a, event int) bool
	// Extra contains optional named helper functions in request order.
	Extra []func(g, a, b int) bool
}

type Action struct {
	Actor int    `json:"actor"`
	Event string `json:"event"`
}

type Search struct {
	Size     int       `json:"size"`
	Symmetry bool      `json:"symmetry"`
	States   int       `json:"states"`
	Depth    int       `json:"depth"`
	Replay   *[]Action `json:"replay,omitempty"`
}

type Result struct {
	Verdict verify.Verdict `json:"verdict"`
	Reason  string         `json:"reason,omitempty"`
	Checked uint64         `json:"checked"`
	Failed  string         `json:"failed,omitempty"` // global, local, pair, effect
	Trace   *[]Action      `json:"trace,omitempty"`  // non-nil only on reproduced counterexample
}

// Atom describes an input projection, never a source expression received
// from an executable. Argument is 0 for shared, 1 or 2 for a worker.
type Atom struct {
	Argument int    `json:"argument"`
	Index    int    `json:"index"`
	Enum     bool   `json:"enum,omitempty"`
	Name     string `json:"name"` // field or constructor name; empty for Bool
}

type Helper struct {
	ID       string `json:"id"`
	Arity    int    `json:"arity"` // number of workers, 0..2
	Function string `json:"function,omitempty"`
	If       []Atom `json:"if,omitempty"`
	Then     Atom   `json:"then"`
}

type Selection struct {
	Kept    []int  `json:"kept,omitempty"` // ordered pool indices
	Rounds  int    `json:"rounds"`
	Pairs   uint64 `json:"pairs"`
	Bound   string `json:"bound,omitempty"`
	Problem string `json:"problem,omitempty"` // no inductive subset found; never a reachable path
}

const MaxSize = 1024
