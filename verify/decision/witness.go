package decision

import "strings"

// Witness pins the source and execution protocol separately from the draws.
// Observations must be recomputed. Keep the witness in a trusted location:
// matching labels do not authenticate it. A new build is a retest, not replay.
type Witness struct {
	Subject  string   `json:"subject"`
	Protocol string   `json:"protocol"`
	Choices  []Choice `json:"choices"`
}

// Replay opens a private copy only for the original experiment.
func (w Witness) Replay(subject, protocol string) (*Tape, error) {
	if strings.TrimSpace(subject) == "" || strings.TrimSpace(protocol) == "" || w.Subject != subject || w.Protocol != protocol || w.Choices == nil {
		return nil, ErrDrift
	}
	return Strict(w.Choices), nil
}

// Retest uses the same choices on an explicitly different target and the
// same protocol. This is not evidence of identical observed results.
func (w Witness) Retest(variant, protocol string) (*Tape, error) {
	if strings.TrimSpace(w.Subject) == "" || strings.TrimSpace(variant) == "" || variant == w.Subject {
		return nil, ErrDrift
	}
	return w.Replay(w.Subject, protocol)
}
