package synth

import (
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/parser"
)

// The two sides of this cut are interleaved, with an unused field in the
// middle. Neither the expression nor the report is supplied by the planner.
const auditPolicy = `package choices
type Seen = Snapshot{a: Bool, b: Bool, logged: Bool, c: Bool, d: Bool}
type Action = Allow | Deny | Wait
synth func choose(o Seen) Action
law first(v Seen) requires v.a { choose(v) == Deny }
law second(v Seen) requires v.c { choose(v) == Deny }
law third(v Seen) requires v.d { choose(v) == Deny }
law allow(v Seen) requires !v.a && !v.c && !v.d && v.b { choose(v) == Allow }
law wait(v Seen) requires !v.a && !v.c && !v.d && !v.b { choose(v) == Wait }
`

func auditExpr(t *testing.T, source string) ast.Expr {
	t.Helper()
	expr, err := parser.ParseExpr(source, ast.Pos{Line: 1, Col: 1})
	if err != nil {
		t.Fatal(err)
	}
	return expr
}

func auditCut(t *testing.T) (*Table, *ast.Match, PlanReport) {
	t.Helper()
	table, err := Analyze(auditPolicy)
	if err != nil {
		t.Fatal(err)
	}
	root := auditExpr(t, `match (match o.a {
  false => match o.c { false => match o.d { false => false; true => true }; true => true }
  true => true
}) { false => match o.b { false => Wait; true => Allow }; true => Deny }`)
	return table, root.(*ast.Match), PlanReport{
		Shape: "cut", Rows: 32, Axes: []string{"a", "b", "logged", "c", "d"}, Unused: []string{"logged"},
		Cut: []string{"a", "c", "d"}, Rest: []string{"b"}, Polarity: cutPolarity, TableSizes: []int{8, 4}, Masks: 1,
	}
}

func TestValidateDecisionOriginalAndReparsed(t *testing.T) {
	table, cut, report := auditCut(t)
	e := emitter{Table: table, remaining: maxNodes}
	flat, err := e.decision(table.Axes, table.Results)
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range []ast.Expr{cut, flat} {
		if root == flat {
			report.Shape, report.Cut, report.Polarity = "flat", nil, ""
			report.Rest, report.TableSizes = []string{"a", "b", "c", "d"}, []int{16}
		}
		if err := validateDecision(table, root, &report); err != nil || report.Validated != 32 {
			t.Fatalf("%s: checked %d: %v", report.Shape, report.Validated, err)
		}
		fn := *table.Target
		fn.Body = &ast.Block{Result: root}
		out := format.File(&ast.File{Package: "choices", Decls: []ast.Decl{&fn}})
		file, err := parser.Parse(string(out))
		if err != nil {
			t.Fatal(err)
		}
		parsed := file.Decls[0].(*ast.FuncDecl).Body.Result
		if err := validateDecision(table, parsed, &report); err != nil || report.Validated != 32 {
			t.Fatalf("reparsed %s: checked %d: %v", report.Shape, report.Validated, err)
		}
	}
}

func TestValidateDecisionRejectsTampering(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Table, *ast.Match, *PlanReport)
	}{
		{"omitted row", func(table *Table, _ *ast.Match, p *PlanReport) {
			table.Results = table.Results[:31]
			p.Rows = 31
		}},
		{"wrong stride", func(table *Table, _ *ast.Match, _ *PlanReport) { table.Axes[2].Stride = 2 }},
		{"declared field order", func(table *Table, _ *ast.Match, _ *PlanReport) {
			names := table.File.Decls[0].(*ast.TypeDecl).Ctors[0].FieldNames
			names[0], names[1] = names[1], names[0]
		}},
		{"partition order", func(_ *Table, _ *ast.Match, p *PlanReport) { p.Cut[1], p.Cut[2] = p.Cut[2], p.Cut[1] }},
		{"overlapping axes", func(_ *Table, _ *ast.Match, p *PlanReport) { p.Rest = []string{"a", "b"} }},
		{"missing unused axis", func(_ *Table, _ *ast.Match, p *PlanReport) { p.Unused = nil }},
		{"wrong size", func(_ *Table, _ *ast.Match, p *PlanReport) { p.TableSizes[1] = 2 }},
		{"wrong shape", func(_ *Table, _ *ast.Match, p *PlanReport) { p.Shape = "flat" }},
		{"wrong polarity", func(_ *Table, _ *ast.Match, p *PlanReport) { p.Polarity = "inverted" }},
		{"inverted equivalent wire", func(_ *Table, root *ast.Match, _ *PlanReport) {
			ast.Walk(root.Scrut, func(n ast.Node) {
				if m, ok := n.(*ast.Match); ok {
					for _, arm := range m.Arms {
						if b, ok := arm.Body.(*ast.BoolLit); ok {
							b.Value = !b.Value
						}
					}
				}
			})
			root.Arms[0].Body, root.Arms[1].Body = root.Arms[1].Body, root.Arms[0].Body
		}},
		{"exchanged inputs and metadata", func(_ *Table, root *ast.Match, p *PlanReport) {
			root.Scrut.(*ast.Match).Scrut.(*ast.Field).Name = "b"
			root.Arms[0].Body.(*ast.Match).Scrut.(*ast.Field).Name = "a"
			p.Cut[0], p.Rest[0] = "b", "a"
		}},
		{"wrong receiver", func(_ *Table, root *ast.Match, _ *PlanReport) {
			root.Scrut.(*ast.Match).Scrut.(*ast.Field).X = &ast.Ident{Name: "other"}
		}},
		{"wrong leaf type", func(_ *Table, root *ast.Match, _ *PlanReport) { root.Arms[1].Body = &ast.BoolLit{} }},
		{"duplicate wire arm", func(_ *Table, root *ast.Match, _ *PlanReport) { root.Arms[1].Pat = root.Arms[0].Pat }},
		{"missing arm", func(_ *Table, root *ast.Match, _ *PlanReport) { root.Arms = root.Arms[:1] }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			table, root, report := auditCut(t)
			report.Validated = report.Rows
			tc.mutate(table, root, &report)
			if err := validateDecision(table, root, &report); err == nil || report.Validated == report.Rows {
				t.Fatalf("accepted corrupted decision: %+v, %v", report, err)
			}
		})
	}
}

func TestValidateDecisionLateMismatch(t *testing.T) {
	table, root, report := auditCut(t)
	// Preserve independence of logged, so only full result evaluation catches it.
	table.Results[27], table.Results[31] = "Allow", "Allow"
	err := validateDecision(table, root, &report)
	if err == nil || !strings.Contains(err.Error(), "row 27") || report.Validated != 27 {
		t.Fatalf("checked %d, expected disagreement at row 27: %v", report.Validated, err)
	}
}
