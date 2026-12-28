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
