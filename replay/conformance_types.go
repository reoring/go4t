package replay

import (
	"time"

	"github.com/reoring/go4t/verify"
	c "github.com/reoring/go4t/verify/conformance"
)

const (
	Matched Outcome = "MATCHED"
	Invalid Outcome = "INVALID"
)

// Expansion is chosen from a matched model pre-state, command and prescribed
// fault only. Events may be empty (an implementation-only step). Additional
// marks follow model marks; an additional budget cannot relax a model limit.
type Expansion struct {
	Events     []string
	Fault      string
	Additional []c.Mark
	Cost       *uint64
}

// Plan describes a test-owned deterministic adapter. Commands is its allowed
// input alphabet (including fault injection). Nil Expand means one-to-one by
// name. Otherwise false means the command is disabled at this model state.
// Project must not mutate the fixture or read hidden data into the report.
// Build identifiers pin the projection, expansion and capability definitions.
type Plan[T any] struct {
	Test         string
	TargetBuild  string
	AdapterBuild string
	PlanBuild    string
	SuiteDigest  string
	// ProgressSubject pins a particular model search when using Unfold.
	ProgressSubject string
	Timeout         time.Duration
	Commands        []string
	Expand          func(state int, command string) (Expansion, bool)
	Project         func(T) (c.Observation, error)
}

// Coverage counts unique reference edges. Traversed counts all model events
// grouped into applied commands; Observed and Matched require a direct 1:1
// checkpoint. Command comparisons and faults have separate denominators.
type Coverage struct {
	Model       c.Counts `json:"model"`
	Mapped      int      `json:"mapped"`
	Traversed   int      `json:"traversed"`
	Observed    int      `json:"observed"`
	Matched     int      `json:"matched"`
	Traces      int      `json:"traces"`
	Commands    int      `json:"commands"`
	Checkpoints int      `json:"checkpoints"`
	Reads       int      `json:"reads"`
	Effects     int      `json:"effects"`
	Faults      int      `json:"faults"`
}

// ConformanceResult concerns one implementation-to-model relationship only.
// Verdict is TESTED only for a complete match. Trace and Prefix are zero-based
// trace number and number of commands applied (zero = initial comparison).
type ConformanceResult struct {
	Outcome     Outcome        `json:"outcome"`
	Verdict     verify.Verdict `json:"verdict,omitempty"`
	Subject     string         `json:"subject_sha256"`
	SuiteDigest string         `json:"suite_sha256"`
	TraceDigest string         `json:"trace_sha256"`
	Trace       int            `json:"trace"`
	Prefix      int            `json:"prefix"`
	Difference  c.Difference   `json:"difference"`
	Coverage    Coverage       `json:"coverage"`
}

// Assessment retains the full diagnostic, but not the position of a witness.
// Protocol must pin the reference suite, adapter, plan, scope and limits when
// comparing different builds. For one subject its suite digest suffices.
func (r ConformanceResult) Assessment(property, protocol string) verify.Assessment {
	a := verify.Assessment{Subject: r.Subject, Protocol: protocol, Outcome: verify.Inconclusive}
	switch r.Outcome {
	case Diverged:
		d := r.Difference
		id := verify.FailureID{Domain: "conformance", Property: property, Kind: d.Kind, Operation: d.Operation, Field: d.Field, Fault: d.Fault}
		if id.Valid() {
			a.Outcome, a.Failure = verify.Failed, id
		}
	case Matched:
		a.Outcome = verify.Passed
	case Invalid:
		a.Outcome = verify.Invalid
	}
	return a
}

// Probe must reset and replay from scratch, preflight the entire path and
// hold the subject/model/plan fixed. It is not a general retry function.
type Probe func([]string) (ConformanceResult, error)
