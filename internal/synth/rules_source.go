package synth

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/types"
)

func before(a, b ast.Pos) bool {
	return a.Line < b.Line || a.Line == b.Line && a.Col < b.Col
}

// Shared header and when spans are not independent comment anchors in every
// copy. Anchor comments in that region to a row boundary exactly once. Never
// change the original comments used for directive handling or diagnostics.
func (r *ruleExpansion) anchorComments(file *ast.File) {
	if r == nil || len(file.Comments) == 0 {
		return
	}
	g := r.source
	prev := file.PackageEnd
	for _, d := range file.Decls {
		if !before(d.GetPos(), g.Pos) {
			break
		}
		prev = d.GetEnd()
	}
	copied := false
	j := 0
	for i, c := range file.Comments {
		if before(c.Pos, prev) || c.Trailing && before(c.Pos, g.Pos) {
			continue
		}
		if !before(c.Pos, g.End) && !(c.Trailing && c.Pos.Line == g.End.Line) {
			break
		}
		for j < len(g.Rows) && !before(c.Pos, g.Rows[j].End) {
			j++
		}
		if c.Trailing && j > 0 && g.Rows[j-1].End.Line == c.Pos.Line {
			continue // the formatter can keep a trailing row comment
		}
		if !copied {
			file.Comments = slices.Clone(file.Comments)
			copied = true
		}
		anchor := g.End
		if j < len(g.Rows) {
			anchor = g.Rows[j].Pos
		}
		c.Pos, c.End, c.Trailing = anchor, anchor, false
		file.Comments[i] = c
	}
}

// Slice only on the error path. Columns are runes, and a row can span lines.
func rowText(source string, start, end ast.Pos) string {
	pos := ast.Pos{Line: 1, Col: 1}
	from := 0
	for i, ch := range source {
		if pos == start {
			from = i
		}
		if pos == end {
			return source[from:i]
		}
		if ch == '\n' {
			pos.Line, pos.Col = pos.Line+1, 1
		} else {
			pos.Col++
		}
	}
	return source[from:]
}

func (r *ruleExpansion) explain(file *ast.File, err error, laws ...*ast.LawDecl) error {
	if r == nil {
		return err
	}
	for _, law := range laws {
		if law == nil || before(law.Pos, r.source.Pos) || !before(law.Pos, r.source.End) {
			continue
		}
		var detail strings.Builder
		fmt.Fprintf(&detail, "\n%s-%s: source row %s", law.Pos, law.End, rowText(file.Source, law.Pos, law.End))
		for _, row := range r.source.Rows {
			if row.Pos == law.Pos {
				for w := row.When; w != nil; w = w.Parent {
					fmt.Fprintf(&detail, " (when %s-%s)", w.Pos, w.End)
				}
				break
			}
		}
		out := format.File(&ast.File{Package: file.Package, Decls: []ast.Decl{law}})
		_, statement, _ := strings.Cut(string(out), "\n\n")
		fmt.Fprintf(&detail, "\nexpanded: %s", strings.TrimSpace(statement))
		if diagnostic, ok := err.(*types.Error); ok {
			diagnostic.Msg += detail.String()
		} else {
			err = fmt.Errorf("%w%s", err, detail.String())
		}
	}
	return err
}

// A separate proof may use different binders or even precede its row. Map a
// checker diagnostic by the emitted declaration's name, not by line number
// in the unexpanded input or by parsing the diagnostic text.
func (r *ruleExpansion) checkedError(original, emitted *ast.File, err error) error {
	var diagnostic *types.Error
	if r == nil || !errors.As(err, &diagnostic) {
		return err
	}
	for _, decl := range emitted.Decls {
		if before(diagnostic.Pos, decl.GetPos()) || !before(diagnostic.Pos, decl.GetEnd()) {
			continue
		}
		var name string
		switch d := decl.(type) {
		case *ast.LawDecl:
			name = d.Name
		case *ast.ProofDecl:
			name = d.Name
		default:
			return err
		}
		for _, d := range original.Decls {
			if law, ok := d.(*ast.LawDecl); ok && law.Name == name {
				return r.explain(original, err, law)
			}
		}
	}
	return err
}
