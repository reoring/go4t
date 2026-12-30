// Package mutation evaluates detection under a fixed comparison protocol.
// It never edits a target or executes commands from an evidence file.
package mutation

import (
	"strings"

	"github.com/reoring/go4t/verify"
)

// Mutation declares immutable target IDs and acceptable alternatives before
// observing any failure. Every field of an expected ID must match exactly.
type Mutation struct {
	Name     string             `json:"name"`
	Baseline string             `json:"baseline"`
	Variant  string             `json:"variant"`
	Protocol string             `json:"protocol"`
	Expected []verify.FailureID `json:"expected"`
}

type Outcome string

const (
	Caught         Outcome = "CAUGHT"
	Survived       Outcome = "SURVIVED"
	WrongFailure   Outcome = "WRONG_FAILURE"
	InvalidMutant  Outcome = "INVALID_MUTANT"
	Inconclusive   Outcome = "INCONCLUSIVE"
	BaselineFailed Outcome = "BASELINE_FAILED"
)

// Evaluate accepts only a confirmed expected failure after a clean baseline.
// The caller owns the provenance and adequacy of the observation protocol.
func Evaluate(m Mutation, base, variant verify.Assessment) Outcome {
	if strings.TrimSpace(m.Name) == "" || strings.TrimSpace(m.Baseline) == "" ||
		strings.TrimSpace(m.Variant) == "" || strings.TrimSpace(m.Protocol) == "" ||
		m.Baseline == m.Variant || len(m.Expected) == 0 ||
		base.Subject != m.Baseline || variant.Subject != m.Variant ||
		base.Protocol != m.Protocol || variant.Protocol != m.Protocol {
		return InvalidMutant
	}
	matched := false
	for _, id := range m.Expected {
		if !id.Valid() {
			return InvalidMutant
		}
		matched = matched || id == variant.Failure
	}
	if base.Outcome != verify.Passed || base.Failure != (verify.FailureID{}) {
		return BaselineFailed
	}
	switch variant.Outcome {
	case verify.Invalid:
		return InvalidMutant
	case verify.Passed:
		if variant.Failure == (verify.FailureID{}) {
			return Survived
		}
	case verify.Failed:
		if matched {
			return Caught
		}
		if variant.Failure.Valid() {
			return WrongFailure
		}
	}
	return Inconclusive
}
