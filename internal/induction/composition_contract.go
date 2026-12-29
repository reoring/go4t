package induction

import (
	"strings"

	"github.com/reoring/go4t/verify"
	engine "github.com/reoring/go4t/verify/induction"
)

// Names in the resolved plan are source spellings in declaration order.
type component struct {
	Name       string   `json:"name"`
	Owns       []string `json:"owns"`
	Events     []string `json:"events"`
	Guarantees []string `json:"guarantees"`
	Assumes    []string `json:"assumes,omitempty"`
	Reads      []string `json:"reads,omitempty"`
}

type compositionPlan struct {
	Name       string      `json:"name"`
	Effect     string      `json:"effect,omitempty"`
	Components []component `json:"components"`
}

// Owner is the index of the projection group, or -1 for a shared candidate.
type compositionHelper struct {
	Candidate engine.Candidate `json:"candidate"`
	Owner     int              `json:"owner"`
}

type compositionObligation struct {
	Kind      string `json:"kind"` // base, preservation, frame, consequence, effect
	Component string `json:"component,omitempty"`
	Predicate string `json:"predicate,omitempty"`
	Event     string `json:"event,omitempty"`
	Status    string `json:"status"` // NOT_RUN, PROVED, UNKNOWN, BOUNDED
	Reason    string `json:"reason,omitempty"`
}

type compositionAttempt struct {
	Proof       Proof
	Obligations []compositionObligation
}

type compositionTrace struct {
	Report    verify.Report       `json:"report"`
	Failed    string              `json:"failed,omitempty"`    // target or effect name
	Component string              `json:"component,omitempty"` // owner of last event
	Witness   *engine.StepWitness `json:"witness,omitempty"`
}

type compositionEvidence struct {
	compositionPlan
	Selected    []compositionHelper     `json:"selected,omitempty"`
	Obligations []compositionObligation `json:"obligations,omitempty"`
	Trace       *compositionTrace       `json:"trace,omitempty"`
}

// Reserve even generated pattern binders against canonical and source names.
func compositionPrefix(sys *System) string {
	prefix := "_compose"
	for canonical, name := range sys.Program.ModuleNames {
		for strings.HasPrefix(canonical, prefix) || strings.HasPrefix(name, prefix) {
			prefix += "_"
		}
	}
	return prefix
}
