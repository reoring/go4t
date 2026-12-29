package verification

import (
	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify/temporal"
)

// ProgressRequest refers to an already checked, frozen model closure.
type ProgressRequest struct {
	Modules            []*ast.Module
	Program            *types.Program
	Name, Mode         string
	SourceDigest, Tool string
	Options            temporal.Options
	Replay             []byte
	Contract           *contract.Input
}

type progressPlan struct {
	Name, Trigger, Goal     string
	Allowed, Enabled, Taken string
	Events                  []string
	Declared                temporal.Fairness
	Candidates              []string
}

type ProgressReport struct {
	temporal.Result
	Property    string           `json:"property"`
	Mode        string           `json:"fairness_mode"`
	Subject     string           `json:"subject_sha256"`
	Alphabet    []string         `json:"alphabet"`
	Candidates  []string         `json:"candidates,omitempty"`
	TraceDigest string           `json:"trace_sha256,omitempty"`
	Contract    *contract.Report `json:"contract,omitempty"`
}
