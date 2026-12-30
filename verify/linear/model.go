// Package linear checks a recorded history against a deterministic sequential
// specification. It does not certify the implementation on other schedules.
package linear

import "github.com/reoring/go4t/verify"

// Call uses distinct positive boundary ordinals from one observation order.
// A pending call has neither Return nor Output. An observed refusal is a
// completed call whose output must agree with the specification.
type Call[Op, Reply any] struct {
	ID     uint64  `json:"id"`
	Client uint64  `json:"client"`
	Invoke uint64  `json:"invoke"`
	Return *uint64 `json:"return,omitempty"`
	Input  Op      `json:"input"`
	Output *Reply  `json:"output,omitempty"`
}

// Model callbacks must be pure and terminating. Use immutable value states
// with exact Go equality and do not mutate inputs or replies during a check.
type Model[S comparable, Op, Reply any] struct {
	Initial    S
	Apply      func(S, Op) (S, Reply)
	EqualReply func(Reply, Reply) bool
}

// Limits caps configurations across all probes of a check. For conflict
// cores this includes the root and each step of every necessity replay.
type Limits struct {
	Configs int `json:"configs"`
}

type Outcome string

const (
	Linearizable    Outcome = "LINEARIZABLE"
	NonLinearizable Outcome = "NON_LINEARIZABLE"
	Bounded         Outcome = "BOUNDED"
	Unknown         Outcome = "UNKNOWN"
	Invalid         Outcome = "INVALID"
	Unsupported     Outcome = "UNSUPPORTED"
)

// Order lists successful call IDs in sequential order, including any pending
// effects used. Prefix is the first violating response ordinal when certified.
type Result struct {
	Outcome Outcome  `json:"outcome"`
	Order   []uint64 `json:"order,omitempty"`
	Prefix  uint64   `json:"prefix,omitempty"`
	Work    int      `json:"work"`
	Reason  string   `json:"reason,omitempty"`
}

// Assessment projects a result into an attributed probe for implementation
// experiments. Invalid input does not establish a failure of the system.
func (r Result) Assessment(subject, protocol, property string) verify.Assessment {
	a := verify.Assessment{Subject: subject, Protocol: protocol, Outcome: verify.Inconclusive}
	switch r.Outcome {
	case Linearizable:
		a.Outcome = verify.Passed
	case NonLinearizable:
		a.Outcome = verify.Failed
		a.Failure = verify.FailureID{Domain: "linearizability", Property: property, Kind: "NO_LINEARIZATION"}
	case Invalid:
		a.Outcome = verify.Invalid
	}
	return a
}
