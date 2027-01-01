package parser

import "github.com/reoring/go4t/ast"

// AnyDecl distinguishes an explicit selection policy from an ordinary
// bodyless signature. Existing finite consumers must not ignore this marker.
type AnyDecl struct{ *ast.FuncDecl }

// SpecDecl retains the original binders and clauses, not generated laws.
// A zero File.PackagePos denotes a standalone spec without a package header.
type SpecDecl struct {
	ast.FuncDecl
	Open    ast.Pos
	Clauses []SpecClause
}

// SpecClause is a predicate, optionally restricted by a guard. Pos and End
// cover the entire clause, excluding the terminating separator.
type SpecClause struct {
	Pos, End         ast.Pos
	Guard, Predicate ast.Expr
}

func (p *Parser) specDecl() *SpecDecl {
	d := &SpecDecl{}
	d.Pos = p.next().Pos
	d.Name = p.ident()
	d.Params = p.params()
	d.Ret = p.typ()
	p.skipSemis()
	d.Open = p.expectP("{").Pos
	p.skipSemis()
	if p.isP("}") {
		p.fail(p.pos(), "empty spec: expected a predicate")
	}
	for !p.isP("}") {
		clause := SpecClause{Pos: p.pos(), Predicate: p.expr()}
		if p.acceptP("=>") {
			clause.Guard = clause.Predicate
			clause.Predicate = p.expr()
		}
		clause.End = p.end()
		d.Clauses = append(d.Clauses, clause)
		if !p.isP("}") && !p.isP(";") {
			p.fail(p.pos(), "expected a spec clause separator or '}', found %s", p.tok())
		}
		p.skipSemis()
	}
	p.next()
	return d
}
