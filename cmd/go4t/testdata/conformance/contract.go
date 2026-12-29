package conformance

// Only declared diagnostic fields cross the experiment boundary. Position is
// evidence, not part of failure identity: deleting a prefix can shift it.
type Difference struct {
	Kind, Field, Operation, Fault string
}

type Outcome string

const (
	Matched      Outcome = "MATCHED"
	Diverged     Outcome = "DIVERGED"
	Inconclusive Outcome = "INCONCLUSIVE"
	Invalid      Outcome = "INVALID"
)

type Result struct {
	Outcome    Outcome
	Difference Difference
	Prefix     int
}

// A Probe resets its implementation before every path, validates the inputs
// and recomputes the expectation before every command.
type Probe func([]string) Result

// A difference exposes facts available before the common suffix, not raw
// application state or an implementation's answer to the next command.
type Contrast struct {
	Left, Right, Suffix     []string
	BeforeLeft, BeforeRight map[string]bool
	Difference              Difference
}
