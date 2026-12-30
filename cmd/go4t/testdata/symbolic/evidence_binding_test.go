package symbolic

import (
	"fmt"
	"math/bits"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

// The caller selects the original fixture and the claim, independently of
// the submitted source, statements, tactics and search results.
type evidence struct {
	model, proof string
	table        relation
	reached      uint8
}

type evidenceView struct {
	p     *types.Program
	owner string
	decls []ast.Decl
}

type evidenceExpr func(ast.Expr) bool

func evidenceLocal(name string) evidenceExpr {
	return func(e ast.Expr) bool {
		id, ok := e.(*ast.Ident)
		return ok && !id.Placeholder && id.Name == name && types.AnnOf(id).Ref == types.RefLocal
	}
}

func evidenceBool(value bool) evidenceExpr {
	return func(e ast.Expr) bool { b, ok := e.(*ast.BoolLit); return ok && b.Value == value }
}

func evidenceNot(x evidenceExpr) evidenceExpr {
	return func(e ast.Expr) bool { n, ok := e.(*ast.Unary); return ok && n.Op == "!" && x(n.X) }
}

func evidenceBinary(op string, l, r evidenceExpr) evidenceExpr {
	return func(e ast.Expr) bool {
		b, ok := e.(*ast.Binary)
		return ok && b.Op == op && l(b.L) && r(b.R)
	}
}

func (v evidenceView) ctor(name string) evidenceExpr {
	return func(e ast.Expr) bool {
		id, ok := e.(*ast.Ident)
		return ok && types.AnnOf(id).Ref == types.RefCtor && types.AnnOf(id).Ctor.Name == name && v.p.Owners[id.Name] == v.owner
	}
}

func (v evidenceView) call(name string, args ...evidenceExpr) evidenceExpr {
	return func(e ast.Expr) bool {
		c, ok := e.(*ast.Call)
		if !ok || c.Pipe != nil || len(c.Args) != len(args) {
			return false
		}
		id, ok := c.Fn.(*ast.Ident)
		if !ok || types.AnnOf(id).Ref != types.RefFunc || id.Name != name || v.p.Owners[id.Name] != v.owner || v.p.ModuleNames[id.Name] != name {
			return false
		}
		for i, arg := range args {
			if !arg(c.Args[i]) {
				return false
			}
		}
		return true
	}
}

// Only the three closed proof scripts belong here, not a sample or a
// dependency on another proposed law. Exhaustiveness is checked by types.
func (v evidenceView) law(i int, name string, arity int, premise, lhs, rhs evidenceExpr) bool {
	law, ok := v.decls[1+2*i].(*ast.LawDecl)
	proof, inline := v.decls[2+2*i].(*ast.ProofDecl)
	if !ok || !inline || !proof.Inline || proof.Name != name || law.Name != name || v.p.Owners[name] != v.owner ||
		len(law.Params) != arity || len(law.TParams) != 0 || (premise == nil) != (law.Requires == nil) || premise != nil && !premise(law.Requires) {
		return false
	}
	info := v.p.Laws[name]
	if info.Decl != law || info.Proof.Decl != proof || !lhs(law.LHS) || !rhs(law.RHS) {
		return false
	}
	for j, param := range law.Params {
		con, ok := types.Unalias(info.ParamTypes[j]).(*types.TCon)
		if !ok || param.Name != [2]string{"s", "e"}[j] || con.Name != [2]string{"State", "Event"}[j] || v.p.Owners[con.Name] != v.owner {
			return false
		}
	}
	valid := true
	ast.Walk(proof, func(n ast.Node) {
		switch n := n.(type) {
		case *ast.TRefl, *ast.TAbsurd:
		case *ast.TMatch:
			valid = valid && !n.Induction
		case ast.Tactic:
			valid = false
		}
	})
	return valid
}

func (v evidenceView) bind(file, claim string) string {
	if len(v.decls) != 7 {
		return "binding/declarations"
	}
	f, ok := v.decls[0].(*ast.FuncDecl)
	if !ok || f.Body == nil || len(f.Body.Stmts) != 0 || len(f.TParams) != 0 || v.p.Owners[f.Name] != v.owner {
		return "binding/helper"
	}
	s, e := evidenceLocal("s"), evidenceLocal("e")
	truth := evidenceBool(true)
	start := v.call("initial")
	if file == generationFile {
		start = v.call("initial", func(e ast.Expr) bool { n, ok := e.(*ast.IntLit); return ok && n.Value == 0 })
	}
	next, safe := v.call("step", s, e, evidenceBool(false)), v.call("safe", s)
	if claim == "may" {
		project := func(x evidenceExpr) evidenceExpr { return v.call("project", x, truth) }
		if f.Name != "evEdge" || !v.law(0, "evStart", 0, nil, project(start), v.ctor("Clear")) {
			return "binding/start"
		}
		if !v.law(1, "evCover", 2, nil, v.call("evEdge", project(s), e, project(next)), truth) {
			return "binding/coverage"
		}
		reflection := evidenceBinary("||", safe, evidenceBinary("==", project(s), v.ctor("Bad")))
		if !v.law(2, "evReflect", 1, nil, reflection, truth) {
			return "binding/reflection"
		}
		return ""
	}
	field := func(name string) evidenceExpr {
		return func(e ast.Expr) bool {
			x, ok := e.(*ast.Field)
			if !ok || !s(x.X) {
				return false
			}
			a := types.AnnOf(x)
			return a.Ctor == v.p.DataTypes["State"].Ctors[0] && a.Ctor.FieldNames[a.FieldIndex] == name
		}
	}
	region := safe
	switch claim {
	case "safe":
	case "no stale":
		region = evidenceBinary("&&", safe, evidenceBinary("!=", field("phase"), v.ctor("Stale")))
	case "never sent":
		region = evidenceBinary("&&", safe, evidenceNot(field("sent")))
	default:
		return "binding/claim"
	}
	if f.Name != "evInv" || len(f.Params) != 1 || f.Params[0].Name != "s" || !region(f.Body.Result) {
		return "binding/region"
	}
	inv := func(x evidenceExpr) evidenceExpr { return v.call("evInv", x) }
	if !v.law(0, "evBase", 0, nil, inv(start), truth) {
		return "binding/base"
	}
	if !v.law(1, "evPreserve", 2, nil, evidenceBinary("||", evidenceNot(inv(s)), inv(next)), truth) {
		return "binding/preservation"
	}
	if !v.law(2, "evGoal", 1, inv(s), safe, truth) {
		return "binding/consequence"
	}
	return ""
}

// The submitted function need not look like a table. Bind it extensionally
// to all search rows, including unreachable sources, negative cells and the
// omitted coarse destination Open. These are checker-owned ground laws.
func evidenceRows(r relation) string {
	var b strings.Builder
	for a, from := range blockNames {
		for i, event := range eventNames {
			fmt.Fprintf(&b, "law evRow%s%s() { (evEdge(%s,%s,Open)", from, event, from, event)
			for _, to := range blockNames {
				fmt.Fprintf(&b, ",evEdge(%s,%s,%s)", from, event, to)
			}
			b.WriteString(") == (false")
			for to := range blockCount {
				fmt.Fprintf(&b, ",%t", r.has(block(a), i, to))
			}
			b.WriteString(") }\n")
		}
	}
	return b.String()
}

func evidenceCheck(t *testing.T, file, claim string, ev evidence) string {
	t.Helper()
	if ev.model != source(t, file) {
		return "binding/source"
	}
	parse := func(name, text string) *ast.File {
		f, err := parser.Parse(text)
		if err != nil || len(f.Imports) != 0 {
			t.Fatalf("%s must parse without imports: %v", name, err)
		}
		f.Name = name
		return f
	}
	original := parse("model.gt", ev.model)
	mods, err := modules.LoadStandalone(original)
	if err != nil {
		t.Fatal(err)
	}
	entry := mods[len(mods)-1]
	header := "package " + original.Package + "\n"
	entry.Files = append(entry.Files, parse("certificate.gt", header+ev.proof))
	if claim == "may" {
		for _, rows := range ev.table {
			for _, row := range rows {
				if row == 0 || row >= 1<<blockCount {
					return "binding/invalid row"
				}
			}
		}
		entry.Files = append(entry.Files, parse("rows.gt", header+evidenceRows(ev.table)))
	}
	p, err := types.Check(mods)
	if err != nil {
		if d, ok := err.(*types.Error); ok && d.File == "certificate.gt" {
			return "typing/" + d.Msg
		}
		t.Fatal(err)
	}
	checked := p.Modules[len(p.Modules)-1]
	v := evidenceView{p, checked.Path, checked.Files[1].Decls}
	if reason := v.bind(file, claim); reason != "" {
		return reason
	}
	if claim == "may" {
		events := p.DataTypes["Event"].Ctors
		if len(events) != len(eventNames) || len(p.DataTypes["Block"].Ctors) != int(blockCount)+1 {
			return "binding/domain"
		}
		for i, e := range events {
			if e.Name != eventNames[i] || len(e.Fields) != 0 {
				return "binding/events"
			}
		}
	}
	if failures := laws.CheckProgram(p); len(failures) != 0 {
		d := failures[0]
		if len(failures) != 1 || laws.IsFuelFailure(d) || !strings.Contains(d.Msg, ": stuck normal forms differ") {
			t.Fatalf("unexpected proof diagnostics: %v", failures)
		}
		// Identify the failed obligation by its resolved source span, not
		// by matching the printed name of an arbitrary failing law.
		for _, f := range checked.Files[1:] {
			if f.Name != d.File {
				continue
			}
			for _, decl := range f.Decls {
				law, ok := decl.(*ast.LawDecl)
				if ok && law.Pos.Line <= d.Pos.Line && d.Pos.Line <= p.Laws[law.Name].Proof.Decl.End.Line {
					return "law/" + law.Name
				}
			}
		}
		t.Fatalf("failure outside evidence: %v", d)
	}
	if claim != "may" {
		return "accepted"
	}
	// Independent worklist, consuming the exact value checked above.
	seen, done, edges := uint8(1<<clearBlock), uint8(0), 0
	for seen != done {
		a := bits.TrailingZeros8(seen &^ done)
		done |= 1 << a
		for _, row := range ev.table[a] {
			seen |= row
			edges += bits.OnesCount8(row)
		}
	}
	t.Logf("A: checked %d rows × %d destinations; closure blocks=%d edges=%d", len(ev.table)*len(eventNames), blockCount+1, bits.OnesCount8(seen), edges)
	if seen != ev.reached {
		return "closure/reached"
	}
	if seen&(1<<badBlock) != 0 {
		return "closure/Bad"
	}
	return "accepted"
}
