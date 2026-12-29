// Package induction orchestrates inductive safety proofs for go4t models.
package induction

import (
	"time"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
	engine "github.com/reoring/go4t/verify/induction"
)

// System is frozen after type checking and checking all original laws. Modules
// contains unqualified syntax; Program has the resolved copy. Do not mutate either.
type System struct {
	Modules     []*ast.Module
	Program     *types.Program
	Package     string
	Constructor string
	Fields      []string
	Events      []string
	Target      string
	Subject     string
	ProofFile   string
}

type Limits struct {
	Pairs   uint64        `json:"pairs"`
	States  int           `json:"states"`
	Timeout time.Duration `json:"timeout_ns"`
}

// Proof owns only the generated file. Status is PROVED, NOT_RUN, UNKNOWN
// or BOUNDED per obligation, never a verdict on the entire system.
type Proof struct {
	Subject      string `json:"subject_sha256"`
	Region       string `json:"region_sha256"`
	Base         string `json:"base"`
	Preservation string `json:"preservation"`
	Consequence  string `json:"consequence"`
	Reason       string `json:"reason,omitempty"`
	Branches     int    `json:"branches"`
	Checks       int    `json:"checks"`
	Source       []byte `json:"-"`
}

func (p Proof) Complete() bool {
	return p.Base == "PROVED" && p.Preservation == "PROVED" && p.Consequence == "PROVED" && len(p.Source) != 0
}

type Report struct {
	Verdict         verify.Verdict       `json:"verdict"`
	Reason          string               `json:"reason,omitempty"`
	Target          string               `json:"target"`
	Subject         string               `json:"subject_sha256,omitempty"`
	Alphabet        []string             `json:"alphabet,omitempty"`
	Events          *[]string            `json:"events,omitempty"` // only a confirmed path; [] denotes the initial state
	Tool            string               `json:"tool,omitempty"`
	Automatic       bool                 `json:"automatic"`
	Requested       []string             `json:"requested,omitempty"`
	Limits          Limits               `json:"limits"`
	Candidates      []engine.Candidate   `json:"candidates,omitempty"`
	Direct          *Proof               `json:"direct,omitempty"`
	Proof           Proof                `json:"proof"`
	ExecutionLength string               `json:"execution_length,omitempty"`
	ProofFile       string               `json:"proof_file,omitempty"`
	Artifacts       map[string]string    `json:"sha256,omitempty"`
	Composition     *compositionEvidence `json:"composition,omitempty"`
	*engine.Observation
}
