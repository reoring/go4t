package mutation

import (
	"slices"
	"strings"

	"github.com/reoring/go4t/verify"
)

// Diagnosis describes one observation, not equivalence, coverage, or the gate
// for a corpus. In particular a different failure is not a detection.
type Diagnosis string

const (
	NotReached      Diagnosis = "NOT_REACHED"
	NotInfected     Diagnosis = "NOT_INFECTED"
	Masked          Diagnosis = "MASKED"
	NotObserved     Diagnosis = "NOT_OBSERVED"
	MissingProperty Diagnosis = "MISSING_PROPERTY"
	Detected        Diagnosis = Diagnosis(Caught)
	Unknown         Diagnosis = "UNKNOWN"
)

// Trace records one instrumented occurrence in a concrete run. Events are the
// ordered input identities (including payloads); At indexes the probed event,
// and Branch identifies the branch actually executed there. Pin the setup,
// site, observation boundary, read projection and oracle in the protocol.
//
// Local is the immediate result, Final the value at the boundary after any
// downstream processing, and Read the projection actually given to the oracle.
// Use immutable, comparable snapshots. A nil stage is missing evidence, not a
// zero value. Do not combine stages from different runs or occurrences.
type Trace[L, F, R comparable] struct {
	Assessment verify.Assessment
	Events     []string
	At         int
	Branch     string
	Local      *L
	Final      *F
	Read       *R
}

// Diagnose identifies the first lost stage on a matched pair. observe is the
// pinned, pure projection; checking it again rejects stale or unrelated reads.
// The caller must isolate the edit and execute the same oracle on both reads.
func Diagnose[L, F, R comparable](m Mutation, site string, base, variant Trace[L, F, R], observe func(F) R) Diagnosis {
	gate := Evaluate(m, base.Assessment, variant.Assessment)
	if gate != Survived && gate != Caught || strings.TrimSpace(site) == "" ||
		base.At < 0 || base.At >= len(base.Events) || base.At != variant.At ||
		!slices.Equal(base.Events, variant.Events) || strings.TrimSpace(base.Branch) == "" || base.Branch != variant.Branch ||
		base.Local == nil || variant.Local == nil || base.Final == nil || variant.Final == nil ||
		base.Read == nil || variant.Read == nil || observe == nil {
		return Unknown
	}
	for _, event := range base.Events {
		if strings.TrimSpace(event) == "" {
			return Unknown
		}
	}
	if observe(*base.Final) != *base.Read || observe(*variant.Final) != *variant.Read {
		return Unknown
	}
	reached := base.Branch == site
	infected := *base.Local != *variant.Local
	propagated := *base.Final != *variant.Final
	observed := *base.Read != *variant.Read
	switch {
	case !reached && infected, !infected && propagated, !propagated && observed, !observed && gate == Caught:
		return Unknown // a later difference cannot be attributed to this occurrence
	case !reached:
		return NotReached
	case !infected:
		return NotInfected
	case !propagated:
		return Masked
	case !observed:
		return NotObserved
	case gate == Survived:
		return MissingProperty
	default:
		return Detected
	}
}
