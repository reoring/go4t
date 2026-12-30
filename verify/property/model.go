// Package property runs repeatable generated tests, never proof tactics.
package property

import (
	"context"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/shrink"
)

// Codec describes a bounded input domain. Draw must go through the tape for
// every choice and must not rely on seed/index on replay. Encode records a
// concrete reduced input using the same sites, kinds and constructor order.
type Codec[T any] struct {
	Draw   func(tape *decision.Tape, seed, index int64) (T, error)
	Encode func(tape *decision.Tape, value T) error
	Equal  func(a, b T) bool
}

// Property identifies one test boundary. Check receives immutable values.
// Invalid rejects an input before observing the implementation. An error
// or inconclusive observation can never be reported as a counterexample.
type Property[T any] struct {
	Subject  string
	Protocol string
	Codec    Codec[T]
	Check    func(context.Context, T) (verify.Assessment, error)
	Strategy *shrink.Strategy[T]
}

// Options replays regressions before generating Trials additional inputs.
// ShrinkBudget zero disables reduction. With Replay set, no new trials or
// regressions may be requested; choices must be consumed exactly.
type Options struct {
	Seed         int64               `json:"seed"`
	Trials       int                 `json:"trials"`
	ShrinkBudget int                 `json:"shrink_budget"`
	Regressions  [][]decision.Choice `json:"regressions,omitempty"`
	Replay       *[]decision.Choice  `json:"replay,omitempty"`
}

// Result reports executed trials, not universal validity. A reduced witness
// is published only after decoding it and reproducing the same failure.
type Result struct {
	Verdict     verify.Verdict    `json:"verdict"`
	Reason      string            `json:"reason,omitempty"`
	Regressions int               `json:"regressions"`
	Fresh       int               `json:"fresh"`
	Accepted    int               `json:"accepted"`
	Rejected    int               `json:"rejected"`
	Failure     *verify.FailureID `json:"failure,omitempty"`
	Choices     []decision.Choice `json:"choices,omitempty"`
	Probes      int               `json:"probes,omitempty"`
	Minimal     bool              `json:"minimal,omitempty"`
}
