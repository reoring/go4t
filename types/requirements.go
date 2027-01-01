package types

import "github.com/reoring/go4t/ast"

// Requirements holds checked syntax and editor information, not an executable
// Program. Its target has a type but no implementation.
type Requirements struct {
	program *Program
}

// CheckRequirements checks standalone modules after synthesis declarations
// have been lowered to one monomorphic signature and ordinary declarations.
// It type checks laws and authored tactics without attempting to prove them.
func CheckRequirements(modules []*ast.Module) (*Requirements, error) {
	if len(modules) == 0 || len(modules[len(modules)-1].Files) != 1 {
		return nil, NewError(ast.Pos{Line: 1, Col: 1}, "expected a single-file requirements entry module")
	}
	entry := modules[len(modules)-1].Files[0]
	if len(entry.Imports) != 0 {
		imp := entry.Imports[0]
		return nil, &Error{File: entry.Name, Pos: imp.Pos, End: imp.End, Msg: "standalone source cannot import packages"}
	}
	p, err := check(modules, true)
	if err != nil {
		return nil, err
	}
	return &Requirements{program: p}, nil
}

// Entry returns the checked, lowered file with its expression annotations.
func (r *Requirements) Entry() *ast.File {
	files := r.program.Files
	return files[len(files)-1]
}

// PositionIndex builds an index over the checked source spans.
func (r *Requirements) PositionIndex() *PositionIndex {
	return r.program.PositionIndex()
}

// TypeString renders a type using the given file's source names.
func (r *Requirements) TypeString(t Type, file string) string {
	return r.program.TypeString(t, file)
}
