// Package format prints canonical go4t source from its surface AST.
package format

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/parser"
)

// Source parses and formats a complete source file. Parse errors are unchanged.
func Source(src []byte) ([]byte, error) {
	f, _, err := parser.ParseDocument(string(src))
	if err != nil {
		return nil, err
	}
	return File(f), nil
}

// File formats an unchecked parsed AST, retaining comments and surface sugar.
func File(f *ast.File) []byte {
	p := &printer{comments: f.Comments, source: f.Source}
	// A parsed standalone spec may lack a header. Ordinary generated files
	// also lack positions, but still need their package declaration.
	bareSpec := false
	if f.PackagePos == (ast.Pos{}) && len(f.Decls) > 0 {
		_, bareSpec = f.Decls[0].(*parser.SpecDecl)
	}
	if !bareSpec {
		p.text("package " + f.Package)
		p.anchor(f.PackagePos, f.PackageEnd, 0, p.offset())
	}
	for i := range f.Imports {
		imp := &f.Imports[i]
		p.newline()
		if i == 0 {
			p.newline()
		}
		end := p.mark(imp.Pos, imp.End)
		p.text("import ")
		if imp.Alias != "" {
			p.text(imp.Alias + " ")
		}
		p.text(quote(imp.Path))
		end()
	}
	for _, d := range f.Decls {
		if proof, ok := d.(*ast.ProofDecl); ok {
			if proof.Implicit {
				continue
			}
			if proof.Inline {
				p.text(" ")
				p.decl(d)
				continue
			}
		}
		if p.offset() > 0 {
			p.newline()
			p.newline()
		}
		p.decl(d)
	}
	p.newline()
	return []byte(p.withComments())
}

type span struct {
	pos, end            ast.Pos
	start, stop, indent int
}

type printer struct {
	b           *strings.Builder
	indent, col int
	spans       []span
	comments    []ast.Comment
	source      string
	lineOffsets []int // lazily indexed for comment anchors absent from the AST
	inline      bool  // interpolation expressions cannot introduce literal text newlines
}

func (p *printer) offset() int {
	if p.b == nil {
		return 0
	}
	return p.b.Len()
}
func (p *printer) pad() {
	if p.b == nil {
		p.b = &strings.Builder{}
	}
	if p.col == 0 {
		p.b.WriteString(strings.Repeat("  ", p.indent))
		p.col = 2 * p.indent
	}
}
func (p *printer) text(s string) {
	if s == "" {
		return
	}
	p.pad()
	p.b.WriteString(s)
	p.col += utf8.RuneCountInString(s)
}
func (p *printer) newline() {
	if p.inline {
		p.text("; ")
		return
	}
	p.b.WriteByte('\n')
	p.col = 0
}
func (p *printer) anchor(pos, end ast.Pos, start, stop int) {
	if len(p.comments) > 0 && pos.Line != 0 {
		p.spans = append(p.spans, span{pos, end, start, stop, p.indent})
	}
}
func (p *printer) mark(pos, end ast.Pos) func() {
	p.pad()
	start := p.offset()
	return func() { p.anchor(pos, end, start, p.offset()) }
}
func (p *printer) token(s string, pos ast.Pos) {
	p.pad()
	start := p.offset()
	p.text(s)
	end := pos
	end.Col += utf8.RuneCountInString(s)
	p.anchor(pos, end, start, p.offset())
}
func closePos(end ast.Pos) ast.Pos {
	if end.Col > 1 {
		end.Col--
	}
	return end
}

// If the header and opening brace carry separate comments, joining them
// would attach two line comments to the same output offset.
func (p *printer) openAfter(header, pos ast.Pos) {
	if header.Line < pos.Line && p.hasComments(header, pos) {
		p.newline()
	} else {
		p.text(" ")
	}
	p.open(pos)
}

func (p *printer) open(pos ast.Pos)  { p.token("{", pos); p.indent++; p.newline() }
func (p *printer) close(end ast.Pos) { p.indent--; p.newline(); p.token("}", closePos(end)) }
func (p *printer) comma(i int) {
	if i > 0 {
		p.text(", ")
	}
}
func (p *printer) names(names []string) { p.text(strings.Join(names, ", ")) }
func (p *printer) typeNames(names []string) {
	if len(names) > 0 {
		p.text("[")
		p.names(names)
		p.text("]")
	}
}
func (p *printer) tparam(t ast.TypeParam) {
	p.text(t.Name)
	if t.Arity > 0 {
		p.text("[" + strings.TrimSuffix(strings.Repeat("_, ", t.Arity), ", ") + "]")
	}
	if len(t.Constraints) > 0 {
		p.text(" " + strings.Join(t.Constraints, " + "))
	}
}
func (p *printer) tparams(ts []ast.TypeParam) {
	if len(ts) == 0 {
		return
	}
	p.text("[")
	for i, t := range ts {
		p.comma(i)
		p.tparam(t)
	}
	p.text("]")
}
func (p *printer) params(params []ast.Param, start, end ast.Pos) ast.Pos {
	p.token("(", p.delimiterBetween('(', start, end))
	for i, a := range params {
		p.comma(i)
		end := p.mark(a.Pos, a.End)
		if a.Pat != nil {
			p.bindingPattern(a.Pat)
		} else {
			p.text(a.Name)
		}
		if a.Type != nil {
			p.text(" ")
			p.typ(a.Type)
		}
		end()
		start = a.End
	}
	close := p.delimiterBetween(')', start, end)
	p.token(")", close)
	return close
}

func (p *printer) signature(d *ast.FuncDecl) {
	p.text(d.Name)
	p.tparams(d.TParams)
	p.params(d.Params, d.Pos, d.End)
	p.text(" ")
	p.typ(d.Ret)
}

func (p *printer) decl(decl ast.Decl) {
	defer p.mark(decl.GetPos(), decl.GetEnd())()
	switch d := decl.(type) {
	case *ast.ConstDecl:
		p.binding(d.Name, nil, d.Type, d.Value)
	case *ast.FuncDecl:
		if d.Extern != nil {
			p.text("extern ")
		} else if d.Body == nil {
			p.text("synth ")
		}
		p.text("func ")
		p.signature(d)
		if d.Extern != nil {
			p.text(" = " + quote(d.Extern.ImportPath) + "." + d.Extern.Name)
		} else if d.Body != nil {
			p.text(" ")
			p.block(d.Body)
		}
	case *parser.AnyDecl:
		p.text("synth any func ")
		p.signature(d.FuncDecl)
	case *parser.SpecDecl:
		p.text("spec ")
		p.signature(&d.FuncDecl)
		p.openAfter(d.Ret.GetEnd(), d.Open)
		for i, c := range d.Clauses {
			if i > 0 {
				p.newline()
			}
			end := p.mark(c.Pos, c.End)
			p.clause(c.Guard, c.Predicate)
			end()
		}
		p.close(d.End)
	case *parser.RulesDecl:
		p.text("rules " + d.Name)
		header := p.params(d.Params, d.Pos, d.End)
		p.openAfter(header, p.delimiterBetween('{', header, d.End))
		p.ruleRows(d.Rows, nil)
		p.close(d.End)
	case *parser.InvariantDecl:
		p.law("invariant", d.LawDecl)
	case *ast.LawDecl:
		p.law("law", d)
	case *ast.ProofDecl:
		if d.Implicit {
			return
		}
		p.token("proof", d.Pos)
		if !d.Inline {
			p.text(" " + d.Name)
			p.params(d.Params, d.Pos, d.End)
		}
		p.text(" ")
		p.tacticBlock(p.delimiterBetween('{', d.Pos, d.Body.GetPos()), d.End, d.Body)
	case *ast.AliasDecl:
		p.text("alias " + d.Name)
		p.typeNames(d.TParams)
		p.text(" = ")
		p.typ(d.Type)
	case *ast.TypeDecl:
		p.text("type " + d.Name)
		p.typeNames(d.TParams)
		p.text(" = ")
		for i, c := range d.Ctors {
			if i > 0 {
				p.text(" | ")
			}
			end := p.mark(c.Pos, c.End)
			if !d.Shorthand {
				p.text(c.Name)
			}
			if len(c.FieldNames) > 0 {
				p.record(c.Pos, c.End, len(c.Fields), func(i int) { p.text(c.FieldNames[i] + ": "); p.typ(c.Fields[i]) })
			} else if len(c.Fields) > 0 {
				p.text("(")
				for i, t := range c.Fields {
					p.comma(i)
					p.typ(t)
				}
				p.text(")")
			}
			end()
		}
		if len(d.Deriving) > 0 {
			p.text(" deriving ")
			p.names(d.Deriving)
		}
	case *ast.ClassDecl:
		p.text("class " + d.Name + "[")
		p.tparam(d.Param)
		p.text("]")
		if d.Super != "" {
			p.text(" : " + d.Super + "[" + d.Param.Name + "]")
		}
		p.text(" ")
		p.open(d.Pos)
		for i, m := range d.Methods {
			if i > 0 {
				p.newline()
			}
			end := p.mark(m.Pos, m.End)
			p.text(m.Name)
			p.tparams(m.TParams)
			p.params(m.Params, m.Pos, m.End)
			p.text(" ")
			p.typ(m.Ret)
			end()
		}
		p.close(d.End)
	case *ast.InstanceDecl:
		p.text("instance " + d.Class + "[" + d.TypeCon)
		p.typeNames(d.Params)
		p.text("]")
		if len(d.Context) > 0 {
			p.text(" given ")
			for i, c := range d.Context {
				p.comma(i)
				end := p.mark(c.Pos, c.End)
				p.text(c.Class + "[" + c.Param + "]")
				end()
			}
		}
		p.text(" ")
		p.open(d.Pos)
		for i, m := range d.Methods {
			if i > 0 {
				p.newline()
				p.newline()
			}
			end := p.mark(m.Pos, m.End)
			p.text(m.Name + "(")
			p.names(m.Params)
			p.text(") ")
			p.block(m.Body)
			end()
		}
		p.close(d.End)
	default:
		panic(fmt.Sprintf("format: unsupported declaration %T", d))
	}
}

func (p *printer) clause(guard, value ast.Expr) {
	if guard == nil {
		p.statementExpr(value)
		return
	}
	p.statementExpr(guard)
	p.text(" ")
	start := exprStart(value)
	p.token("=>", p.delimiterBetween('=', guard.GetEnd(), start))
	if guard.GetEnd().Line < start.Line {
		p.indent++
		p.newline()
		p.expr(value, 0)
		p.indent--
	} else {
		p.text(" ")
		p.expr(value, 0)
	}
}

// Rows are flat in the surface tree. Consume the contiguous rows of this
// group, using shared When nodes (not guard equality) to identify children.
func (p *printer) ruleRows(rows []parser.RuleRow, parent *parser.When) int {
	i := 0
	for i < len(rows) {
		row := &rows[i]
		group := row.When
		if group != parent {
			for group != nil && group.Parent != parent {
				group = group.Parent
			}
			if group == nil {
				break
			}
		}
		if i > 0 {
			p.newline()
		}
		if group != parent {
			p.token("when", group.Pos)
			p.text(" ")
			p.expr(group.Guard, 0)
			header := group.Guard.GetEnd()
			p.openAfter(header, p.delimiterBetween('{', header, group.End))
			i += p.ruleRows(rows[i:], group)
			p.close(group.End)
			continue
		}
		end := p.mark(row.Pos, row.End)
		p.text(row.Name)
		p.token(":", p.delimiterBetween(':', row.Pos, exprStart(row.Guard)))
		p.text(" ")
		p.clause(row.Guard, row.Result)
		end()
		i++
	}
	return i
}

func (p *printer) law(keyword string, d *ast.LawDecl) {
	p.text(keyword + " " + d.Name)
	p.tparams(d.TParams)
	bodyStart := p.params(d.Params, d.Pos, d.End)
	wrapped := false
	if d.Requires != nil {
		clauses := d.RequiresClauses
		if len(clauses) == 0 {
			clauses = []ast.Expr{d.Requires}
		}
		wrapped = len(clauses) > 1
		if !wrapped {
			q := &printer{}
			q.expr(d.Requires, 0)
			wrapped = strings.Contains(q.b.String(), "\n") || p.col+len(" requires  {")+utf8.RuneCountInString(q.b.String()) > 80
		}
		if wrapped {
			p.indent++
		}
		// Anchor leading comments to each written requires, not its operand.
		for _, clause := range clauses {
			if wrapped {
				p.newline()
			} else {
				p.text(" ")
			}
			p.token("requires", p.delimiterBetween('r', bodyStart, exprStart(clause)))
			p.text(" ")
			p.expr(clause, 0)
			bodyStart = clause.GetEnd()
		}
		if wrapped {
			p.indent--
			p.newline()
		}
	}
	open := p.delimiterBetween('{', bodyStart, exprStart(d.LHS))
	if wrapped {
		p.open(open)
	} else {
		p.openAfter(bodyStart, open)
	}
	if d.Predicate {
		p.lawPredicate(d.LHS, 0)
	} else {
		// Comparisons do not associate (ADR 0019): a comparison on either side
		// of the equation keeps its parentheses.
		p.expr(d.LHS, precedence["=="]+1)
		p.text(" == ")
		p.expr(d.RHS, precedence["=="]+1)
	}
	p.close(d.End)
}

// Comparisons in a predicate's Boolean/pipeline chain need explicit grouping:
// ordinary expression formatting would recreate an ambiguous law body.
func (p *printer) lawPredicate(expr ast.Expr, parent int) {
	binary, ok := expr.(*ast.Binary)
	if call, yes := expr.(*ast.Call); yes && call.Pipe != nil {
		binary, ok = call.Pipe, true
	}
	if !ok || binary.Op != "&&" && binary.Op != "||" && binary.Op != "|>" {
		if ok && binary.Op == "==" {
			parent = precedence["=="] + 1
		}
		p.expr(expr, parent)
		return
	}
	defer p.mark(exprStart(expr), expr.GetEnd())()
	prec := precedence[binary.Op]
	if prec < parent {
		p.text("(")
	}
	p.lawPredicate(binary.L, prec)
	p.text(" " + binary.Op + " ")
	p.lawPredicate(binary.R, prec+1)
	if prec < parent {
		p.text(")")
	}
}

func (p *printer) tacticBlock(pos, end ast.Pos, tactic ast.Tactic) {
	p.open(pos)
	p.tactic(tactic)
	p.close(end)
}

func (p *printer) tactic(tactic ast.Tactic) {
	defer p.mark(tactic.GetPos(), tactic.GetEnd())()
	switch t := tactic.(type) {
	case *ast.TRefl:
		p.text("refl")
	case *ast.TAuto:
		p.text("auto")
	case *ast.TAbsurd:
		p.text("absurd")
	case *ast.TSample:
		p.text("sample(" + strconv.FormatInt(t.Count, 10) + ")")
	case *ast.TMatch:
		if t.Induction {
			p.text("induction ")
		} else {
			p.text("match ")
		}
		var scrutinee ast.Expr = t.Var
		if t.Scrut != nil {
			scrutinee = t.Scrut
		}
		// Parentheses preserve the Scrut/Var distinction for `(x)`.
		if _, ident := t.Scrut.(*ast.Ident); ident {
			p.text("(")
			p.expr(scrutinee, 0)
			p.text(")")
		} else {
			p.expr(scrutinee, 0)
		}
		if t.Bare {
			return
		}
		p.text(" ")
		p.open(p.delimiterBetween('{', scrutinee.GetEnd(), t.End))
		for i, arm := range t.Arms {
			if i > 0 {
				p.newline()
			}
			end := p.mark(arm.Pos, arm.End)
			if p.multilineTacticArm(arm) {
				p.text("| ")
			}
			p.tacticArm(arm)
			end()
		}
		p.close(t.End)
	case *ast.TIf:
		p.text("if ")
		p.expr(t.Cond, 0)
		p.text(" ")
		thenEnd := p.delimiterBetween('}', t.Then.GetEnd(), t.Else.GetPos())
		if thenEnd != (ast.Pos{}) {
			thenEnd.Col++
		}
		p.tacticBlock(p.delimiterBetween('{', t.Cond.GetEnd(), t.Then.GetPos()), thenEnd, t.Then)
		p.text(" else ")
		p.tacticBlock(p.delimiterBetween('{', t.Then.GetEnd(), t.Else.GetPos()), t.End, t.Else)
	case *ast.TRewrite:
		p.text("rewrite ")
		p.expr(t.Law, 0)
		p.text("(")
		for i, arg := range t.Args {
			p.comma(i)
			p.expr(arg, 0)
		}
		p.text(") ")
		argsEnd := t.Law.GetEnd()
		if len(t.Args) > 0 {
			argsEnd = t.Args[len(t.Args)-1].GetEnd()
		}
		p.tacticBlock(p.delimiterBetween('{', argsEnd, t.Body.GetPos()), t.End, t.Body)
	default:
		panic(fmt.Sprintf("format: unsupported tactic %T", t))
	}
}

func (p *printer) tacticArm(arm ast.TacticArm) {
	if alternatives, ok := arm.Pat.(*ast.POr); ok {
		for i, alternative := range alternatives.Alts {
			if i > 0 {
				p.text(" | ")
			}
			p.pattern(alternative)
		}
	} else {
		p.pattern(arm.Pat)
	}
	p.text(" => ")
	p.tactic(arm.Body)
}

func (p *printer) multilineTacticArm(arm ast.TacticArm) bool {
	switch arm.Body.(type) {
	case *ast.TRefl, *ast.TAuto, *ast.TAbsurd:
	default:
		return true
	}
	q := &printer{indent: p.indent, col: p.col, comments: p.comments}
	q.tacticArm(arm)
	return strings.Contains(q.b.String(), "\n")
}

func (p *printer) typ(t ast.Type) {
	defer p.mark(t.GetPos(), t.GetEnd())()
	switch t := t.(type) {
	case *ast.TypeName:
		p.text(t.Name)
		if len(t.Args) > 0 {
			p.text("[")
			for i, a := range t.Args {
				p.comma(i)
				p.typ(a)
			}
			p.text("]")
		}
	case *ast.FuncType:
		p.text("func(")
		for i, a := range t.Params {
			p.comma(i)
			p.typ(a)
		}
		p.text(") ")
		p.typ(t.Ret)
	case *ast.TupleType:
		p.text("(")
		for i, a := range t.Elems {
			p.comma(i)
			p.typ(a)
		}
		p.text(")")
	default:
		panic(fmt.Sprintf("format: unsupported type %T", t))
	}
}

func (p *printer) binding(name string, pat ast.Pattern, typ ast.Type, value ast.Expr) {
	p.text("let ")
	if pat == nil {
		p.text(name)
	} else {
		p.bindingPattern(pat)
	}
	if typ != nil {
		p.text(": ")
		p.typ(typ)
	}
	p.text(" = ")
	p.expr(value, 0)
}
func (p *printer) block(b *ast.Block) {
	defer p.mark(b.Pos, b.End)()
	p.open(b.Pos)
	for _, s := range b.Stmts {
		switch s := s.(type) {
		case *ast.LetStmt:
			end := p.mark(s.Pos, s.End)
			p.binding(s.Name, s.Pat, s.Type, s.Value)
			end()
		case *ast.ExprStmt:
			p.statementExpr(s.X)
		case *ast.FuncDecl:
			p.decl(s)
		default:
			panic(fmt.Sprintf("format: unsupported statement %T", s))
		}
		p.newline()
	}
	p.statementExpr(b.Result)
	p.close(b.End)
}

// Layout rejects a leading minus where the preceding statement could end.
// Parentheses are required to keep a negative expression a separate statement.
func (p *printer) statementExpr(e ast.Expr) {
	if negativeStart(e) {
		p.text("(")
		p.expr(e, 0)
		p.text(")")
		return
	}
	p.expr(e, 0)
}

func negativeStart(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.IntLit:
		return e.Value < 0
	case *ast.Unary:
		return e.Op == "-"
	case *ast.Binary:
		return negativeStart(e.L)
	case *ast.Call:
		return e.Pipe != nil && negativeStart(e.Pipe.L)
	}
	return false
}

func (p *printer) bindingPattern(pat ast.Pattern) {
	_, variable := pat.(*ast.PVar)
	if variable {
		p.text("(")
	}
	p.pattern(pat)
	if variable {
		p.text(")")
	}
}

var precedence = map[string]int{"|>": 1, "||": 2, "&&": 3, "==": 4, "!=": 4, "<": 4, "<=": 4, ">": 4, ">=": 4, "+": 5, "-": 5, "*": 6, "/": 6, "%": 6}

func exprStart(e ast.Expr) ast.Pos {
	switch e := e.(type) {
	case *ast.Binary:
		return exprStart(e.L)
	case *ast.Call:
		if e.Pipe != nil {
			return exprStart(e.Pipe.L)
		}
		return exprStart(e.Fn)
	case *ast.Field:
		return exprStart(e.X)
	case *ast.RecordUpdate:
		return exprStart(e.X)
	case *ast.Lambda:
		if e.Partial && !e.Section {
			return exprStart(e.Body)
		}
	}
	return e.GetPos()
}
func (p *printer) expr(e ast.Expr, parent int) {
	defer p.mark(exprStart(e), e.GetEnd())()
	prec := 9
	switch e := e.(type) {
	case *ast.IntLit:
		if e.Value < 0 {
			prec = 7
		}
	case *ast.Binary:
		prec = precedence[e.Op]
	case *ast.Call:
		if e.Pipe != nil {
			prec = 1
		} else {
			prec = 8
		}
	case *ast.Field, *ast.RecordUpdate:
		prec = 8
	case *ast.Unary:
		prec = 7
	case *ast.Lambda:
		if !e.Partial {
			prec = 0
		}
	case *ast.If, *ast.Match, *ast.Do:
		prec = 0
	}
	parens := prec < parent
	// A comment between the left operand and '-' puts the operator at
	// the start of a line. Keep it inside an expression delimiter so the
	// lexer cannot interpret that line as a new negative expression.
	if op, ok := e.(*ast.Binary); ok && op.Op == "-" && p.hasComments(op.L.GetEnd(), op.Pos) {
		parens = true
	}
	if parens {
		p.text("(")
	}
	switch e := e.(type) {
	case *ast.Ident:
		if e.Placeholder {
			p.text("_")
		} else {
			p.text(e.Name)
		}
	case *ast.IntLit:
		if e.Text != "" {
			p.text(e.Text)
		} else {
			p.text(strconv.FormatInt(e.Value, 10))
		}
	case *ast.FloatLit:
		text := strconv.FormatFloat(e.Value, 'g', -1, 64)
		if !strings.ContainsAny(text, ".eE") {
			text += ".0"
		}
		p.text(text)
	case *ast.BoolLit:
		p.text(strconv.FormatBool(e.Value))
	case *ast.StringLit:
		p.text(quote(e.Value))
	case *ast.Interp:
		p.text("\"")
		for i, t := range e.Texts {
			q := quote(t)
			p.text(q[1 : len(q)-1])
			if i < len(e.Exprs) {
				pos := e.Pos
				if i < len(e.Starts) {
					pos = e.Starts[i]
					pos.Col -= 2
				}
				p.token("${", pos)
				old := p.inline
				p.inline = true
				p.expr(e.Exprs[i], 0)
				p.inline = old
				p.text("}")
			}
		}
		p.text("\"")
	case *ast.Unary:
		p.text(e.Op)
		p.expr(e.X, 7)
	case *ast.Binary:
		p.binary(e)
	case *ast.Call:
		if e.Pipe != nil {
			p.binary(e.Pipe)
		} else {
			p.expr(e.Fn, 8)
			p.token("(", e.Pos)
			for i, a := range e.Args {
				p.comma(i)
				if section, ok := a.(*ast.Lambda); ok && section.Section {
					if _, projection := section.Body.(*ast.Field); projection {
						p.expr(a, 0)
					} else {
						p.expr(section.Body, 0)
					}
				} else {
					p.expr(a, 0)
				}
			}
			p.token(")", closePos(e.End))
		}
	case *ast.Field:
		if _, integer := e.X.(*ast.IntLit); integer && e.Index >= 0 {
			// Without parentheses, (0).1 would lex as a float.
			p.text("(")
			p.expr(e.X, 0)
			p.text(")")
		} else {
			p.expr(e.X, 8)
		}
		p.text("." + e.Name)
	case *ast.RecordLit:
		p.text(e.Ctor)
		p.record(e.Pos, e.End, len(e.Values), func(i int) { p.field(e.Names[i], e.Values[i]) })
	case *ast.RecordUpdate:
		p.expr(e.X, 8)
		p.record(e.Pos, e.End, len(e.Values), func(i int) { p.field(e.Names[i], e.Values[i]) })
	case *ast.ListLit:
		p.text("[")
		for i, a := range e.Elems {
			p.comma(i)
			p.expr(a, 0)
		}
		p.text("]")
	case *ast.TupleLit:
		p.text("(")
		for i, a := range e.Elems {
			p.comma(i)
			p.expr(a, 0)
		}
		p.text(")")
	case *ast.Lambda:
		if e.Partial {
			if e.Section {
				p.text("(")
			}
			p.expr(e.Body, 0)
			if e.Section {
				p.text(")")
			}
		} else {
			p.text("func")
			p.params(e.Params, e.Pos, e.End)
			p.text(" => ")
			p.expr(e.Body, 0)
		}
	case *ast.BlockExpr:
		p.block(e.Block)
	case *ast.If:
		p.text("if ")
		p.expr(e.Cond, 0)
		p.text(" ")
		p.expr(e.Then, 0)
		p.text(" else ")
		p.expr(e.Else, 0)
	case *ast.Match:
		p.text("match ")
		p.expr(e.Scrut, 0)
		p.text(" ")
		p.open(e.Pos)
		arms := e.Arms
		if e.SourceArms != nil {
			arms = e.SourceArms
		}
		for i, a := range arms {
			if i > 0 {
				p.newline()
			}
			end := p.mark(a.Pos, a.End)
			// A line cannot start with "-" (ADR 0019), so an arm whose pattern
			// starts with a negative literal takes the leading separator too.
			if !p.inline && (p.multilineArm(a) || i > 0 && negativePattern(a.Pat)) {
				p.text("| ")
			}
			p.arm(a)
			end()
		}
		p.close(e.End)
	case *ast.Do:
		p.text("do ")
		p.open(e.Pos)
		for _, s := range e.Stmts {
			switch s := s.(type) {
			case *ast.DoLet:
				end := p.mark(s.Pos, s.End)
				p.binding(s.Name, s.Pat, s.Type, s.Value)
				end()
			case *ast.DoBind:
				end := p.mark(s.Pos, s.End)
				if s.Pat != nil {
					p.bindingPattern(s.Pat)
				} else {
					p.text(s.Name)
				}
				p.text(" <- ")
				p.expr(s.X, 0)
				end()
			case *ast.DoExpr:
				p.statementExpr(s.X)
			case *ast.FuncDecl:
				p.decl(s)
			default:
				panic(fmt.Sprintf("format: unsupported do statement %T", s))
			}
			p.newline()
		}
		p.statementExpr(e.Result)
		p.close(e.End)
	default:
		panic(fmt.Sprintf("format: unsupported expression %T", e))
	}
	if parens {
		p.text(")")
	}
}
func quote(s string) string { return strconv.Quote(strings.ReplaceAll(s, "$", "$$")) }
func (p *printer) arm(a ast.Arm) {
	p.pattern(a.Pat)
	if a.Guard != nil {
		p.text(" if ")
		p.expr(a.Guard, 0)
	}
	p.text(" => ")
	p.expr(a.Body, 0)
}

func negativePattern(pat ast.Pattern) bool {
	switch pat := pat.(type) {
	case *ast.POr:
		return len(pat.Alts) > 0 && negativePattern(pat.Alts[0])
	case *ast.PLit:
		switch lit := pat.X.(type) {
		case *ast.IntLit:
			return lit.Value < 0 || strings.HasPrefix(lit.Text, "-")
		case *ast.FloatLit:
			return math.Signbit(lit.Value)
		}
	}
	return false
}

func (p *printer) multilineArm(a ast.Arm) bool {
	// A nested match always opens a new line. Rendering it to measure its
	// height would visit every branch twice at every level of a decision tree.
	if _, ok := a.Body.(*ast.Match); ok {
		return true
	}
	q := &printer{indent: p.indent, col: p.col, comments: p.comments}
	q.arm(a)
	return strings.Contains(q.b.String(), "\n")
}
func (p *printer) binary(e *ast.Binary) {
	if e.Op != "|>" {
		leftPrec := precedence[e.Op]
		if leftPrec == precedence["=="] {
			leftPrec++
		}
		p.expr(e.L, leftPrec)
		p.text(" ")
		p.token(e.Op, e.Pos)
		p.text(" ")
		p.expr(e.R, precedence[e.Op]+1)
		return
	}
	// Measure the entire chain, so all steps agree on whether to break.
	var steps []ast.Expr
	var collect func(ast.Expr)
	collect = func(x ast.Expr) {
		if c, ok := x.(*ast.Call); ok && c.Pipe != nil {
			collect(c.Pipe.L)
			steps = append(steps, c.Pipe.R)
		} else {
			steps = append(steps, x)
		}
	}
	collect(e.L)
	steps = append(steps, e.R)
	q := &printer{inline: true}
	for i, s := range steps {
		if i > 0 {
			q.text(" |> ")
		}
		q.expr(s, 2)
	}
	wrap := !p.inline && p.col+utf8.RuneCountInString(q.b.String()) > 80
	p.expr(steps[0], 1)
	if wrap {
		p.indent++
	}
	for _, s := range steps[1:] {
		if wrap {
			p.newline()
			p.text("|> ")
		} else {
			p.text(" |> ")
		}
		p.expr(s, 2)
	}
	if wrap {
		p.indent--
	}
}
func (p *printer) field(name string, e ast.Expr) {
	defer p.mark(exprStart(e), e.GetEnd())()
	p.text(name + ": ")
	p.expr(e, 0)
}
func (p *printer) record(pos, end ast.Pos, n int, field func(int)) {
	// Render once into a temporary printer state, then keep it if it fits.
	oldB, oldCol, oldSpans := p.b, p.col, p.spans
	p.b = &strings.Builder{}
	p.spans = nil
	p.token("{", pos)
	for i := range n {
		p.comma(i)
		field(i)
	}
	p.text("}")
	text, spans := p.b.String(), p.spans
	p.b, p.col, p.spans = oldB, oldCol, oldSpans
	wrap := !p.inline && (oldCol+utf8.RuneCountInString(text) > 80 || strings.Contains(text, "\n") || p.hasComments(pos, end))
	if !wrap {
		offset := p.offset()
		p.text(text)
		for _, s := range spans {
			s.start += offset
			s.stop += offset
			p.spans = append(p.spans, s)
		}
		return
	}
	p.token("{", pos)
	p.indent++
	p.newline()
	for i := range n {
		if i > 0 {
			p.text(",")
			p.newline()
		}
		field(i)
	}
	p.close(end)
}
func (p *printer) pattern(pat ast.Pattern) {
	defer p.mark(pat.GetPos(), pat.GetEnd())()
	switch a := pat.(type) {
	case *ast.POr:
		for i, alt := range a.Alts {
			if i > 0 {
				p.text(" | ")
			}
			if _, nested := alt.(*ast.POr); nested {
				p.text("(")
				p.pattern(alt)
				p.text(")")
			} else {
				p.pattern(alt)
			}
		}
	case *ast.PVar:
		p.text(a.Name)
	case *ast.PWild:
		p.text("_")
	case *ast.PLit:
		p.expr(a.X, 0)
	case *ast.PCtor:
		if a.List {
			p.listPattern(a)
			break
		}
		p.text(a.Name)
		if len(a.Args) > 0 || !parser.BareConstructorPattern(a.Name) {
			p.text("(")
			for i, x := range a.Args {
				p.comma(i)
				p.pattern(x)
			}
			p.text(")")
		}
	case *ast.PTuple:
		p.text("(")
		for i, x := range a.Elems {
			p.comma(i)
			p.pattern(x)
		}
		p.text(")")
	case *ast.PAs:
		p.text(a.Name + " @ ")
		if _, or := a.Pat.(*ast.POr); or {
			p.text("(")
			p.pattern(a.Pat)
			p.text(")")
		} else {
			p.pattern(a.Pat)
		}
	case *ast.PRecord:
		p.text(a.Ctor)
		n := len(a.Names)
		if a.Rest {
			n++
		}
		p.record(a.Pos, a.End, n, func(i int) {
			if i == len(a.Names) {
				p.text("..")
			} else {
				p.text(a.Names[i] + ": ")
				p.pattern(a.Pats[i])
			}
		})
	default:
		panic(fmt.Sprintf("format: unsupported pattern %T", a))
	}
}

func (p *printer) listPattern(root *ast.PCtor) {
	p.text("[")
	var tail ast.Pattern = root
	for i := 0; ; i++ {
		if ctor, ok := tail.(*ast.PCtor); ok {
			if ctor.Name == "Nil" {
				break
			}
			p.comma(i)
			p.pattern(ctor.Args[0])
			tail = ctor.Args[1]
			continue
		}
		p.text(", ..")
		if _, wild := tail.(*ast.PWild); !wild {
			p.pattern(tail)
		}
		break
	}
	p.text("]")
}
