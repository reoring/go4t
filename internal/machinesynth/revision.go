package machinesynth

// Revision describes one completed search, not a cache entry to deserialize.
// Only SYNTHESIZED has a Machine and independently checked history coverage.
type Revision struct {
	Version        int       `json:"version"`
	Profile        string    `json:"profile"`
	Outcome        string    `json:"outcome"`
	InputSHA256    string    `json:"input_sha256"`
	PreviousSHA256 string    `json:"previous_sha256,omitempty"`
	Search         Counts    `json:"search"`
	Reuse          Reuse     `json:"reuse"`
	Question       *Question `json:"question,omitempty"`
	History        *Coverage `json:"history,omitempty"`
	Machine        *Result   `json:"-"`
}

// Rechecked and Reused account for candidate graph checks only, never the
// final proof, Go export comparison or emitted history replay.
type Reuse struct {
	Mode      string `json:"mode"`
	Reason    string `json:"reason"`
	Rechecked int    `json:"rechecked"`
	Reused    int    `json:"reused"`
}
