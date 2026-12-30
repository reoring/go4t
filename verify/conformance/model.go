// Package conformance works on deterministic finite models. A complete
// transition cover is evidence about a model, not about an implementation.
package conformance

import (
	"errors"
	"time"

	"github.com/reoring/go4t/verify"
)

// Fields contains only deliberately projected, non-secret model observations.
// A missing key is not a false or unknown value.
type Fields map[string]string

// Mark is an ordered checkpoint. Kind is Read or Effect. Target and Value
// are symbolic identities (for example current vs previous), never secrets.
type Mark struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Target string `json:"target,omitempty"`
	Stage  string `json:"stage,omitempty"`
	Value  string `json:"value,omitempty"`
}

const (
	Read   = "read"
	Effect = "effect"
)

// Observation separates required checkpoints from total client calls.
// Cost is an optional upper bound in the model, an actual count on readback.
type Observation struct {
	State Fields  `json:"state"`
	Marks []Mark  `json:"marks,omitempty"`
	Cost  *uint64 `json:"cost,omitempty"`
}

// Difference never copies values from the application. Index in a trace is
// evidence, not part of identity: shrinking a prefix can move the failure.
type Difference struct {
	Kind      string `json:"kind"`
	Field     string `json:"field,omitempty"`
	Operation string `json:"operation,omitempty"`
	Fault     string `json:"fault,omitempty"`
}

// Model exposes the input alphabet in stable order. Allowed defaults to true;
// Observe must project every state, including the initial one. Checkpoints
// describe the transition only, not the destination's state.
type Model[S comparable] struct {
	Initial     S
	Events      []string
	Allowed     func(S, int) bool
	Step        func(S, int) S
	Observe     func(S) Fields
	Checkpoints func(S, int, S) ([]Mark, *uint64)
}

type Limits struct {
	States  int           `json:"states"`
	Edges   int           `json:"edges"`
	Depth   int           `json:"depth"` // -1 unlimited
	Steps   int           `json:"steps"` // sum of emitted path lengths
	Timeout time.Duration `json:"timeout"`
}

// Identity is the immutable reference side of an attributed comparison.
type Identity struct {
	Name     string `json:"name"`
	Subject  string `json:"subject_sha256"`
	Tool     string `json:"tool"`
	Contract string `json:"contract_sha256,omitempty"`
}

// Edge identifies a model transition by source row and alphabet index.
type Edge struct {
	Event int     `json:"event"`
	To    int     `json:"to"`
	Marks []Mark  `json:"marks,omitempty"`
	Cost  *uint64 `json:"cost,omitempty"`
}

type Row struct {
	State Fields `json:"state"`
	Edges []Edge `json:"edges"`
}

type Counts struct {
	States      int `json:"states"`
	Transitions int `json:"transitions"`
	SelfLoops   int `json:"self_loops"`
	Traces      int `json:"traces"`
	Steps       int `json:"steps"`
}

// Suite stores only projected values. Row zero is the initial state. Paths
// are model event labels, not implementation commands. Compare Digest against
// a trusted value from the producer, never a value supplied by the same file.
type Suite struct {
	Version  int        `json:"version"`
	Identity Identity   `json:"identity"`
	Alphabet []string   `json:"alphabet"`
	Rows     []Row      `json:"rows"`
	Paths    [][]string `json:"paths"`
	Counts   Counts     `json:"counts"`
	Digest   string     `json:"suite_sha256"`
}

type Generation struct {
	Verdict verify.Verdict `json:"verdict"`
	Reason  string         `json:"reason,omitempty"`
	Suite   *Suite         `json:"suite,omitempty"`
}

// ErrUnavailable means an input cannot be exercised at this adapter boundary.
// ErrRejected is a refusal by the implementation of a required input.
var ErrUnavailable = errors.New("conformance: unavailable observation or command")
var ErrRejected = errors.New("conformance: implementation rejected a required input")
