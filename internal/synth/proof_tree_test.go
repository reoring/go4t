package synth

import (
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/parser"
)

func TestProofTreeNestedVeto(t *testing.T) {
	// The flat decision repeats the hazard tests after each ordinary choice.
	// A late hazard pins the cut result but not the preceding selectors.
	const source = `package gate
type Seen = {a: Bool, b: Bool, c: Bool, d: Bool, e: Bool, f: Bool, p: Bool, q: Bool, r: Bool, s: Bool, t: Bool}
type Action = Wait | Send | Stop
synth func decide(o Seen) Action
rules decide(x Seen) {
  first: x.p => Stop
  second: x.q => Stop
  third: x.r => Stop
  fourth: x.s => Stop
  fifth: x.t => Stop
  when !x.p && !x.q && !x.r && !x.s && !x.t {
    one: x.a => Send
    two: x.b => Send
    three: x.c => Send
    four: x.d => Send
    five: x.e => Send
    six: x.f => Send
    none: !x.a && !x.b && !x.c && !x.d && !x.e && !x.f => Wait
  }
}
invariant late(other Seen) requires other.t {
  match decide(other) { Send => false; Stop => true; Wait => false }
}
`
	table, err := Analyze(source)
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := EmitWithPlan(table, true)
	if err != nil {
		t.Fatal(err)
	}
	file, err := parser.Parse(string(out))
	if err != nil {
		t.Fatal(err)
	}
	var nested bool
	var late ast.Tactic
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if outer, ok := d.Body.Result.(*ast.Match); ok {
				_, nested = outer.Scrut.(*ast.Match)
			}
		case *ast.ProofDecl:
			if d.Name == "late" {
				late = d.Body
			}
		}
	}
	if !nested || late == nil {
		t.Fatalf("expected a checked cut with a proof of late:\n%s", out)
	}
	splits := 0
	ast.Walk(late, func(n ast.Node) {
		if _, ok := n.(*ast.TMatch); ok {
			splits++
		}
	})
	if splits > 4 {
		t.Fatalf("refined beyond the four unresolved hazards: %d splits\n%s", splits, out)
	}
}

func TestProofTreeGuardedClaims(t *testing.T) {
	// Force a flat decision. Both branches return true under field0.b, but
	// refl alone cannot discard a stuck match on field0.a.
	table, out := emitLibrary(t, chooseBit+`invariant forced(field0 Bits) requires field0.b { choose(field0) }
invariant negative(w Bits) requires !w.a && !w.b { !choose(w) }
invariant copy(other Bits) requires !other.a { choose(other) == other.b }
invariant pinned(t Bits) requires t.a { choose(t) == t.a }
`)
	file, err := parser.Parse(string(out))
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range file.Decls {
		proof, ok := decl.(*ast.ProofDecl)
		if !ok {
			continue
		}
		switch proof.Name {
		case "negative", "pinned":
			if _, ok := proof.Body.(*ast.TRefl); !ok {
				t.Fatalf("split a fully pinned goal %s:\n%s", proof.Name, out)
			}
		case "forced":
			proof.Body = &ast.TRefl{}
		}
	}
	if err := checkCandidate(table.File, format.File(file), table.rules); err == nil || !strings.Contains(err.Error(), "stuck normal forms differ") {
		t.Fatalf("expected the missing split to fail ordinary proof checking, got %v", err)
	}
}

func TestProofTreeBudgets(t *testing.T) {
	table, err := Analyze(chooseBit)
	if err != nil {
		t.Fatal(err)
	}
	e := emitter{Table: table, planned: true, remaining: maxNodes, search: maxProofSearch - 2}
	body, err := e.decision(table.Axes, table.Results)
	if err != nil {
		t.Fatal(err)
	}
	yes := table.File.Decls[2].(*ast.LawDecl)
	no := table.File.Decls[3].(*ast.LawDecl)
	// The pinned decision and its leaf finish exactly at the shared cap.
	if _, err := e.proof(yes, body); err != nil || e.search != maxProofSearch {
		t.Fatalf("exact search limit: %d, %v", e.search, err)
	}
	if _, err := e.proof(no, body); err == nil || !strings.Contains(err.Error(), "UNKNOWN: proof search limit") || !strings.Contains(err.Error(), "law no") {
		t.Fatalf("another statement bypassed the search limit: %v", err)
	}

	// Charge each printed projection, pattern, arm and refl, even when the
	// same field is read on the RHS. It needs only one split on this path.
	e.search = 0
	before := e.remaining
	proof, err := e.proof(no, body)
	if err != nil {
		t.Fatal(err)
	}
	nodes := 1 + len(no.Params) // declaration and inline binders after parsing
	ast.Walk(proof.Body, func(ast.Node) { nodes++ })
	if before-e.remaining != nodes {
		t.Fatalf("charged %d nodes, emitted %d", before-e.remaining, nodes)
	}
	e.remaining = nodes
	if _, err := e.proof(no, body); err != nil || e.remaining != 0 {
		t.Fatalf("exact emission limit: %d left, %v", e.remaining, err)
	}
	e.remaining = nodes - 1
	if _, err := e.proof(no, body); err == nil || !strings.Contains(err.Error(), "UNKNOWN: generated node limit") {
		t.Fatalf("accepted a truncated proof: %v", err)
	}
}

func TestProofTreeRejectsOpaqueSelector(t *testing.T) {
	table, err := Analyze(chooseBit)
	if err != nil {
		t.Fatal(err)
	}
	law := table.File.Decls[2].(*ast.LawDecl)
	for _, planned := range []bool{false, true} {
		e := emitter{Table: table, planned: planned, remaining: maxNodes}
		selector := &ast.Match{Scrut: &ast.Ident{Name: "opaque"}}
		if _, err := e.proof(law, selector); err == nil || !strings.Contains(err.Error(), "UNKNOWN: cannot refine decision selector") {
			t.Fatalf("planned=%v: got %v", planned, err)
		}
	}
}
