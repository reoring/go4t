package nativebind

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/constant"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"unicode/utf8"

	"github.com/reoring/go4t/internal/native"
)

// Check a single parsed expression as the initializer of a variable. Unlike
// AssignableTo on an untyped constant's type, this checks its actual value
// against the target type (including the selected architecture's int width).
func (b *binder) typed(text string, target ast.Expr) (ast.Expr, error) {
	e, err := parser.ParseExprFrom(b.files, "", text, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	spec := &ast.ValueSpec{Names: []*ast.Ident{ast.NewIdent("_")}, Type: target, Values: []ast.Expr{e}}
	file := &ast.File{
		Package: e.Pos(), Name: ast.NewIdent(b.plan.Ref.Package.Name()),
		FileStart: e.Pos(), FileEnd: e.End(),
		Decls: []ast.Decl{&ast.GenDecl{Tok: token.VAR, Specs: []ast.Spec{spec}}},
	}
	if err := b.checker.Files([]*ast.File{file}); err != nil {
		return nil, err
	}
	return ast.Unparen(e), nil
}

func canonical(e ast.Expr) (string, error) {
	var out strings.Builder
	err := format.Node(&out, token.NewFileSet(), e)
	return out.String(), err
}

func (b *binder) fact(axis string, fact *native.Expr) error {
	text := fact.Text
	if text == "" {
		if !token.IsIdentifier(axis) || axis == "_" {
			return fmt.Errorf("not a direct Go field: %q", axis)
		}
		text = "x." + axis
	}
	expr, err := b.boolean(text)
	if err == nil {
		fact.Text = expr
	}
	return err
}

func (b *binder) boolean(text string) (string, error) {
	e, err := b.typed(text, ast.NewIdent("bool"))
	if err != nil {
		return "", err
	}
	if err := b.expression(e); err != nil {
		return "", err
	}
	return canonical(e)
}

// Only scalar input leaves have paths. A promoted selector, method, package
// variable, or the entire raw record is not a leaf.
func (b *binder) path(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.Ident:
		if v.Name == "x" {
			if _, scalar := b.plan.Ref.Input.Underlying().(*types.Basic); scalar {
				return "x"
			}
		}
	case *ast.SelectorExpr:
		id, ok := ast.Unparen(v.X).(*ast.Ident)
		sel := b.info.Selections[v]
		if ok && id.Name == "x" && sel != nil && sel.Kind() == types.FieldVal && len(sel.Index()) == 1 {
			return "x." + v.Sel.Name
		}
	}
	return ""
}

// Walk the typed tree, not the directive text. Removing redundant parentheses
// and resolving aliases before printing lets identical projections share a key.
func (b *binder) expression(e ast.Expr) error {
	switch v := e.(type) {
	case *ast.Ident:
		if _, ok := b.info.Uses[v].(*types.Const); ok {
			return nil
		}
	case *ast.SelectorExpr:
		v.X = ast.Unparen(v.X)
		if id, ok := v.X.(*ast.Ident); ok {
			pkg, imported := b.info.Uses[id].(*types.PkgName)
			if _, c := b.info.Uses[v.Sel].(*types.Const); imported && c {
				id.Name = b.useImport(pkg.Imported())
				return nil
			}
		}
	case *ast.BasicLit:
		if v.Kind == token.INT || v.Kind == token.CHAR || v.Kind == token.STRING {
			return nil
		}
	case *ast.UnaryExpr:
		if v.Op == token.NOT {
			v.X = ast.Unparen(v.X)
			return b.expression(v.X)
		}
	case *ast.BinaryExpr:
		switch v.Op {
		case token.EQL, token.NEQ, token.LAND, token.LOR:
			v.X, v.Y = ast.Unparen(v.X), ast.Unparen(v.Y)
			if err := b.expression(v.X); err != nil {
				return err
			}
			if err := b.expression(v.Y); err != nil {
				return err
			}
			if v.Op == token.EQL || v.Op == token.NEQ {
				return b.comparison(v.X, v.Y)
			}
			return nil
		}
	}
	if path := b.path(e); path != "" {
		b.used[path] = true
		return nil
	}
	return fmt.Errorf("unsupported binding expression %s", types.ExprString(e))
}

func (b *binder) comparison(left, right ast.Expr) error {
	path := b.path(left)
	if path == "" {
		left, right = right, left
		path = b.path(left)
	}
	if path == "" || b.info.TypeOf(left).Underlying().(*types.Basic).Kind() == types.Bool {
		return nil // constant or Boolean; no open-domain witnesses needed
	}
	c := native.Comparison{Left: path, Right: b.path(right)}
	if c.Right == "" {
		v := b.info.Types[right].Value
		switch v.Kind() {
		case constant.String:
			s := constant.StringVal(v)
			if !utf8.ValidString(s) {
				return fmt.Errorf("%s: compared string is not valid UTF-8", path)
			}
			c.Literal, _ = json.Marshal(s)
		case constant.Int:
			c.Literal = json.RawMessage(v.ExactString())
		default:
			return fmt.Errorf("%s: unsupported comparison value %s", path, v)
		}
	}
	b.plan.Comparisons = append(b.plan.Comparisons, c)
	return nil
}
