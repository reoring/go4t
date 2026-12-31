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

func (w Witness) matches(subject, protocol string) bool {
	return strings.TrimSpace(subject) != "" && strings.TrimSpace(protocol) != "" &&
		w.Subject == subject && w.Protocol == protocol && w.Choices != nil
}

// Validate checks attribution and the encoding of each choice without
// retaining the witness. Only executing the original consumer can check
// the actual sites, ready sets and whether the tape was fully consumed.
func (w Witness) Validate(subject, protocol string) error {
	if !w.matches(subject, protocol) {
		return ErrDrift
	}
	view := Tape{entries: w.Choices}
	for _, d := range w.Choices {
		var err error
		if d.Kind == "choice" {
			_, err = view.Choose(d.Site, d.Options)
		} else {
			_, err = view.Input(d.Site, d.Kind, d.Width, nil)
		}
		if err != nil {
			return err
		}
	}
	return view.Finish()
}

// Replay opens a private copy only for the original experiment.
func (w Witness) Replay(subject, protocol string) (*Tape, error) {
	if !w.matches(subject,protocol) {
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
