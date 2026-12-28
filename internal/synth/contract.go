// Package synth derives a finite pure function, then checks its emitted source.
package synth

import "github.com/reoring/go4t/ast"

// Table is a complete, consistent contract. File is the original syntax tree:
// Target occurs in File.Decls, starts at 'synth', ends just after the return
// type, and has no body. It must never reach the ordinary compiler unresolved.
type Table struct {
	File   *ast.File
	Target *ast.FuncDecl
	// Domains maps source type names (including Bool) to literal spellings
	// in declaration order. Results uses the last parameter as fastest axis.
	Domains map[string][]string
	Results []string
}

const (
	maxRows      = 1 << 14
	maxInstances = 1 << 16
	maxNodes     = 1 << 17
)
