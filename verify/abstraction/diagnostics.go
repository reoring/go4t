package abstraction

// Diagnostics do not participate in equivalence or authorize a transition.
type Diagnostics struct {
	Bounded    bool        `json:"bounded,omitempty"`
	Candidates int         `json:"candidates"`
	Fields     []Relevance `json:"fields,omitempty"`
	Guards     []Guard     `json:"guards,omitempty"`
	Fits       []Fit       `json:"fits,omitempty"`
}

type Relevance struct {
	Field   string   `json:"field"`
	Context string   `json:"context,omitempty"`
	Pairs   int      `json:"pairs"`
	Split   int      `json:"split"`
	Status  string   `json:"status"`
	Witness []string `json:"witness,omitempty"`
}

type Guard struct {
	ExplanationRequest
	Guard           string `json:"guard,omitempty"`
	Condition       string `json:"condition,omitempty"`
	Status          string `json:"status"`
	Checked         int    `json:"checked"`
	UnguardedErrors int    `json:"unguarded_errors"`
}

type Fit struct {
	Test       int    `json:"test"`
	Expression string `json:"expression"`
}
