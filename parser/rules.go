package parser

import "github.com/reoring/go4t/ast"

// RulesDecl is a synthesis-only declaration. Its embedded signature supplies
// the target Name, one law parameter and the declaration span, not a new
// function. Rows are in source order, with unexpanded paths to their guards.
type RulesDecl struct {
	ast.FuncDecl
	NamePos, NameEnd ast.Pos
	Rows             []RuleRow
}

// A row's name and source span identify it independently of its result. When
// points to the innermost group; nil means the row is directly under rules.
type RuleRow struct {
	Pos, End      ast.Pos
	Name          string
	Guard, Result ast.Expr
	When          *When
}

// When retains one enclosing span and guard, shared by all descendants.
type When struct {
	Pos, End ast.Pos
	Guard    ast.Expr
	Parent   *When
}

const maxWhenDepth = 64

func (p *Parser) rulesDecl() *RulesDecl {
	d := &RulesDecl{}
	d.Pos = p.next().Pos
	d.NamePos = p.pos()
	d.Name = p.ident()
	d.NameEnd = p.end()
	d.Params = p.params()
	if len(d.Params) != 1 {
		p.fail(d.Pos, "rules must bind exactly one input record")
	}
	p.ruleBlock(d, nil, 0)
	p.finish(d)
	return d
}

func (p *Parser) ruleBlock(d *RulesDecl, parent *When, depth int) {
	p.skipSemis()
	open := p.expectP("{")
	p.skipSemis()
	if p.isP("}") {
		p.fail(open.Pos, "empty rules or when group")
	}
	for !p.isP("}") {
		pos := p.pos()
		name := p.ident()
		if name == "when" && !p.isP(":") {
			if depth == maxWhenDepth {
				p.fail(pos, "UNKNOWN: when nesting limit exceeded (%d)", maxWhenDepth)
			}
			p.whenGuard = true
			guard := p.expr()
			p.whenGuard = false
			group := &When{Pos: pos, Guard: guard, Parent: parent}
			p.ruleBlock(d, group, depth+1)
			group.End = p.end()
		} else {
			p.expectP(":")
			row := RuleRow{Pos: pos, Name: name, Guard: p.expr(), When: parent}
			p.expectP("=>")
			row.Result = p.expr()
			row.End = p.end()
			d.Rows = append(d.Rows, row)
		}
		if !p.isP("}") && !p.isP(";") {
			p.fail(p.pos(), "expected a rule separator or '}', found %s", p.tok())
		}
		p.skipSemis()
	}
	p.next()
}
