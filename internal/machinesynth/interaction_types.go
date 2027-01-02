package machinesynth

// Answer binds a decision to a particular question, not an ordinal in an
// earlier list of choices. These names are always checked against the model.
type Answer struct {
	State string `json:"state"`
	Event string `json:"event"`
	Next  string `json:"next"`
}

type Option struct {
	Next      string `json:"next"`
	Remaining int    `json:"remaining"`
}

type Question struct {
	State      string   `json:"state"`
	Event      string   `json:"event"`
	Candidates int      `json:"candidates"`
	Options    []Option `json:"options"`
}

type Decision struct {
	Question  Question `json:"question"`
	Next      string   `json:"next"`
	Remaining int      `json:"remaining"`
}

// Interaction is a transcript. Only a complete, freshly certified result has
// Requirements and Machine. Neither binary artifacts nor prompts are JSON inputs.
type Interaction struct {
	Version            int        `json:"version"`
	Profile            string     `json:"profile"`
	Outcome            string     `json:"outcome"`
	InputSHA256        string     `json:"input_sha256"`
	Search             Counts     `json:"search"`
	Decisions          []Decision `json:"decisions"`
	Pending            *Question  `json:"question,omitempty"`
	RequirementsSHA256 string     `json:"requirements_sha256,omitempty"`
	History            *Coverage  `json:"history,omitempty"`
	Requirements       []byte     `json:"-"`
	Machine            *Result    `json:"-"`
}
