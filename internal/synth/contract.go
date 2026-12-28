// Package synth derives a finite pure function, then checks its emitted source.
package synth

import "github.com/reoring/go4t/ast"

// Table is a complete, consistent contract. File retains the original source
// and comments with grouped rows expanded to ordinary law declarations.
// Target occurs in File.Decls, starts at 'synth', ends just after the return
// type, and has no body. It must never reach the ordinary compiler unresolved.
type Table struct {
	File   *ast.File
	Target *ast.FuncDecl
	// Axes is the resolved input layout in mixed-radix order. Field is
	// empty for a scalar parameter, otherwise it names a direct projection.
	Axes []Axis
	// Domains maps source type names (including Bool) to literal spellings
	// in declaration order. Results uses the last parameter as fastest axis.
	Domains map[string][]string
	Results []string
	rules   *ruleExpansion
	// Invariants are ordinary laws in File, but never defining equations.
	obligations map[string]bool
	claims      map[*ast.LawDecl]claimPlan
}

type Axis struct {
	Parameter string
	Field     string
	Type      string
	Stride    int
}

const (
	maxRows      = 1 << 14
	maxInstances = 1 << 16
	maxNodes     = 1 << 17
)

// decisionPlan represents one exact shape on the original record. A cut
// appears as a single outer match on a Bool-valued match tree.
type decisionPlan struct {
	Root   ast.Expr
	Report PlanReport
}

// PlanReport describes an internal optimization, never an extra native stage.
type PlanReport struct {
	Shape      string   `json:"shape"`
	Axes       []string `json:"axes"`
	Rows       int      `json:"rows"`
	Unused     []string `json:"unused,omitempty"`
	Cut        []string `json:"cut,omitempty"`
	Rest       []string `json:"rest,omitempty"`
	Polarity   string   `json:"polarity,omitempty"`
	TableSizes []int    `json:"table_sizes"`
	Masks      int      `json:"masks"`
	Truncated  bool     `json:"truncated"`
	Reason     string   `json:"reason,omitempty"`
	Attempts   []string `json:"attempts"`
	Nodes      int      `json:"nodes"`
	Validated  int      `json:"validated"`
}

// ObligationReport records evidence about an independent law, not a raw Go run.
type ObligationReport struct {
	Name         string          `json:"name"`
	Premises     int             `json:"premises"`
	Examined     int             `json:"examined"`
	Proof        string          `json:"proof"`
	Status       string          `json:"status"`
	Dependencies []string        `json:"dependencies,omitempty"`
	Input        map[string]bool `json:"input,omitempty"`
	Expected     string          `json:"expected,omitempty"`
	Actual       string          `json:"actual,omitempty"`
}

// Evidence may describe a rejected attempt. Only a nil error permits use of
// the returned source; native comparison has further gates before publication.
type Evidence struct {
	Plan        *PlanReport        `json:"plan,omitempty"`
	Obligations []ObligationReport `json:"obligations,omitempty"`
}

// Failure distinguishes a confirmed false law from an inconclusive proof.
type Failure struct {
	Phase   string
	Outcome string
	Defined bool // defining program checked before this failure
	Err     error
}

func (f *Failure) Error() string { return f.Phase + ": " + f.Err.Error() }
func (f *Failure) Unwrap() error { return f.Err }
