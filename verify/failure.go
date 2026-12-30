package verify

import "strings"

// FailureID names a violation independently of its position in a witness.
// Use stable public labels, not observed values or formatted diagnostics.
type FailureID struct {
	Domain    string `json:"domain"`
	Property  string `json:"property"`
	Kind      string `json:"kind"`
	Operation string `json:"operation,omitempty"`
	Field     string `json:"field,omitempty"`
	Fault     string `json:"fault,omitempty"`
}

func (id FailureID) Valid() bool {
	return strings.TrimSpace(id.Domain) != "" && strings.TrimSpace(id.Property) != "" && strings.TrimSpace(id.Kind) != ""
}

// Outcome concerns a single observation, not a proof verdict. Failed requires
// a concrete violation; a stopped proof or incomplete search is Inconclusive.
type Outcome string

const (
	Passed       Outcome = "PASSED"
	Failed       Outcome = "FAILED"
	Invalid      Outcome = "INVALID"
	Inconclusive Outcome = "INCONCLUSIVE"
)

// Assessment binds an observation to an immutable target and a protocol
// (reference, property, adapter, scope and limits). Witnesses are separate.
type Assessment struct {
	Subject  string    `json:"subject"`
	Protocol string    `json:"protocol"`
	Outcome  Outcome   `json:"outcome"`
	Failure  FailureID `json:"failure"`
}

// SameFailure is deliberately stricter than comparing IDs across variants.
func (a Assessment) SameFailure(b Assessment) bool {
	return a == b && a.Outcome == Failed && a.Failure.Valid() &&
		strings.TrimSpace(a.Subject) != "" && strings.TrimSpace(a.Protocol) != ""
}
