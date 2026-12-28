package synth

import (
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/parser"
)

// Diagnostic tests also exercise malformed, manually constructed decisions.
func inspectClaim(t *Table, root ast.Expr, law *ast.LawDecl, report *ObligationReport) error {
	d, err := readDecision(t, root)
	if err != nil {
		return err
	}
	return d.inspectClaim(t, law, report)
}

func auditClaim(t *testing.T, source string) *ast.LawDecl {
	t.Helper()
	file, err := parser.Parse("package choices\nlaw " + source)
	if err != nil {
		t.Fatal(err)
	}
	return file.Decls[0].(*ast.LawDecl)
}

func TestInspectClaimEnumCut(t *testing.T) {
	table, root, _ := auditCut(t)
	positive := auditClaim(t, `allowed(x Seen) requires x.logged requires !x.a && !x.c && !x.d {
  match choose(x) { Deny => false; Wait => true; Allow => true }
}`)
	var report ObligationReport
	if err := inspectClaim(table, root, positive, &report); err != nil || report.Premises != 2 || report.Examined != 2 || report.Input != nil {
		t.Fatalf("allowed: %+v: %v", report, err)
	}
	negative := auditClaim(t, `neverAllow(x Seen) requires x.logged && !x.a {
  match choose(x) { Wait => true; Allow => false; Deny => true }
}`)
	err := inspectClaim(table, root, negative, &report)
	var failure *Failure
	want := map[string]bool{"a": false, "b": true, "logged": true, "c": false, "d": false}
	if !errors.As(err, &failure) || failure.Phase != "obligations" || failure.Outcome != "COUNTEREXAMPLE" ||
		report.Premises != 8 || report.Examined != 4 || !maps.Equal(report.Input, want) || report.Actual != "Allow" || report.Expected != "Deny | Wait" {
		t.Fatalf("neverAllow: %+v: %v", report, err)
	}
	// A direct equation expects a constructor, not the truth of a predicate.
	law := auditClaim(t, `alwaysDeny(x Seen) requires !x.b { choose(x) == Deny }`)
	err = inspectClaim(table, root, law, &report)
	if !errors.As(err, &failure) || failure.Outcome != "COUNTEREXAMPLE" || report.Premises != 16 || report.Examined != 4 ||
		report.Actual != "Wait" || report.Expected != "Deny" || report.Input["logged"] {
		t.Fatalf("alwaysDeny: %+v: %v", report, err)
	}
}

func auditFlat(t *testing.T, table *Table) ast.Expr {
	t.Helper()
	e := emitter{Table: table, remaining: maxNodes}
	root, err := e.decision(table.Axes, table.Results)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestInspectClaimLateVetoAndOriginalOrder(t *testing.T) {
	table, cut, _ := auditCut(t)
	veto := auditClaim(t, `veto(x Seen) requires x.d requires x.logged && x.d { choose(x) == Deny }`)
	wait := auditClaim(t, `stay(x Seen) requires !x.a && x.logged && !x.a { choose(x) == Wait }`)
	// In the cut, b=true (Allow, row 12) is visited before d=true
	// (Deny, row 5), but the latter is the first failure in input order.
	want := map[string]bool{"a": false, "b": false, "logged": true, "c": false, "d": true}
	for _, tc := range []struct {
		name     string
		root     ast.Expr
		examined int
	}{{"flat", auditFlat(t, table), 6}, {"cut", cut, 4}} {
		var report ObligationReport
		if err := inspectClaim(table, tc.root, veto, &report); err != nil || report.Premises != 8 || report.Examined != 1 {
			t.Fatalf("%s veto: %+v: %v", tc.name, report, err)
		}
		err := inspectClaim(table, tc.root, wait, &report)
		var failure *Failure
		if !errors.As(err, &failure) || failure.Outcome != "COUNTEREXAMPLE" || report.Premises != 8 || report.Examined != tc.examined ||
			!maps.Equal(report.Input, want) || report.Expected != "Wait" || report.Actual != "Deny" {
			t.Fatalf("%s order: %+v: %v", tc.name, report, err)
		}
	}
}

func TestInspectClaimEqualResidualsKeepRHS(t *testing.T) {
	table, err := Analyze(`package choices
type Flags = {early: Bool, mode: Bool, ready: Bool, spare: Bool}
synth func check(o Flags) Bool
law before(x Flags) requires !x.mode { check(x) == x.early }
law after(x Flags) requires x.mode { check(x) == x.ready }
`)
	if err != nil {
		t.Fatal(err)
	}
	cut := auditExpr(t, `match (match o.early { false => false; true => true }) {
  false => match o.mode { false => false; true => match o.ready { false => false; true => true } }
  true => match o.mode { false => true; true => match o.ready { false => false; true => true } }
}`)
	// Pinning mode leaves identical nonconstant subtrees. early drops out
	// of the decision, but must still be split if it occurs on the RHS.
	copyReady := auditClaim(t, `current(y Flags) requires y.mode { check(y) == y.ready }`)
	copyEarly := auditClaim(t, `previous(y Flags) requires y.mode { check(y) == y.early }`)
	want := map[string]bool{"early": false, "mode": true, "ready": true, "spare": false}
	for _, root := range []ast.Expr{auditFlat(t, table), cut} {
		var report ObligationReport
		if err := inspectClaim(table, root, copyReady, &report); err != nil || report.Premises != 8 || report.Examined != 2 {
			t.Fatalf("current: %+v: %v", report, err)
		}
		err := inspectClaim(table, root, copyEarly, &report)
		var failure *Failure
		if !errors.As(err, &failure) || failure.Outcome != "COUNTEREXAMPLE" || report.Premises != 8 || report.Examined != 4 ||
			!maps.Equal(report.Input, want) || report.Expected != "false" || report.Actual != "true" {
			t.Fatalf("previous: %+v: %v", report, err)
		}
	}
}

func TestInspectClaimAnalyzedHelperOnly(t *testing.T) {
	const claim = `guarded(x Seen) requires x.d && held(x) requires !x.a { choose(x) == Allow }`
	table, err := Analyze(auditPolicy + `func held(s Seen) Bool { s.logged && s.d }
invariant ` + claim)
	if err != nil {
		t.Fatal(err)
	}
	root := auditFlat(t, table)
	law := table.File.Decls[len(table.File.Decls)-1].(*ast.LawDecl)
	var report ObligationReport
	err = inspectClaim(table, root, law, &report)
	var failure *Failure
	want := map[string]bool{"a": false, "b": false, "logged": true, "c": false, "d": true}
	if !errors.As(err, &failure) || failure.Outcome != "COUNTEREXAMPLE" || report.Premises != 4 || report.Examined != 1 ||
		!maps.Equal(report.Input, want) || report.Expected != "Allow" || report.Actual != "Deny" {
		t.Fatalf("guarded: %+v: %v", report, err)
	}
	// A different statement with the same name must not borrow this cube.
	other := auditClaim(t, `guarded(x Seen) requires held(x) { choose(x) == Deny }`)
	err = inspectClaim(table, root, other, &report)
	if err == nil || report.Examined != 0 || report.Input != nil {
		t.Fatalf("unresolved helper: %+v: %v", report, err)
	}
}

func TestInspectClaimBoolAndRHSOnlyField(t *testing.T) {
	table, err := Analyze(`package choices
type Flags = {ready: Bool, shown: Bool, expected: Bool, extra: Bool}
synth func check(input Flags) Bool
law copy(v Flags) { check(v) == v.ready }
`)
	if err != nil {
		t.Fatal(err)
	}
	root := auditExpr(t, `match input.ready { false => false; true => true }`)
	var report ObligationReport
	for _, src := range []string{
		`active(y Flags) requires y.ready { check(y) }`,
		`inactive(y Flags) requires !y.ready { !check(y) }`,
		`copyField(y Flags) requires y.shown { check(y) == y.ready }`,
	} {
		if err := inspectClaim(table, root, auditClaim(t, src), &report); err != nil || report.Premises != 8 || report.Input != nil {
			t.Fatalf("%s: %+v: %v", src, report, err)
		}
	}
	for _, tc := range []struct {
		src              string
		input            map[string]bool
		expected, actual string
		examined         int
	}{
		{`agrees(y Flags) requires y.shown { check(y) == y.expected }`,
			map[string]bool{"ready": false, "shown": true, "expected": true, "extra": false}, "true", "false", 4},
		{`never(y Flags) requires !y.shown { !check(y) }`,
			map[string]bool{"ready": true, "shown": false, "expected": false, "extra": false}, "false", "true", 2},
	} {
		err := inspectClaim(table, root, auditClaim(t, tc.src), &report)
		var failure *Failure
		if !errors.As(err, &failure) || failure.Outcome != "COUNTEREXAMPLE" || report.Premises != 8 ||
			report.Examined != tc.examined || !maps.Equal(report.Input, tc.input) || report.Expected != tc.expected || report.Actual != tc.actual {
			t.Fatalf("%s: %+v: %v", tc.src, report, err)
		}
	}
}

func TestInspectClaimRejectsMalformedEvidence(t *testing.T) {
	table, root, _ := auditCut(t)
	for _, src := range []string{
		`bad(x Seen) requires x.logged && !x.logged { choose(x) == Deny }`,
		`bad(x Seen) requires x.missing { choose(x) == Deny }`,
		`bad(x Seen) requires missing(x) { choose(x) == Deny }`,
		`bad(x Seen) { choose(x) == true }`,
		`bad(x Seen) { choose(o) == Deny }`,
		`bad(x Seen) { match choose(x) { Wait => false; Deny => true } }`,
		`bad(x Seen) { match choose(x) { Wait => false; Allow => true; Allow => false } }`,
		`bad(x Seen) requires x.a { match choose(x) { Deny => false; Wait => true; Allow => Wait } }`,
	} {
		var report ObligationReport
		err := inspectClaim(table, root, auditClaim(t, src), &report)
		var f *Failure
		if err == nil || errors.As(err, &f) && f.Outcome == "COUNTEREXAMPLE" || report.Input != nil {
			t.Fatalf("%s: %+v: %v", src, report, err)
		}
	}
	// The first row looks like a refutation, but the frozen body is corrupt.
	root.Arms[1].Body = &ast.Ident{Name: "Missing"}
	var report ObligationReport
	err := inspectClaim(table, root, auditClaim(t, `bad(x Seen) { choose(x) == Deny }`), &report)
	var f *Failure
	if err == nil || errors.As(err, &f) && f.Outcome == "COUNTEREXAMPLE" || report.Input != nil {
		t.Fatalf("corrupt decision: %+v: %v", report, err)
	}
}

func TestInspectClaimChecksLaterRepresentative(t *testing.T) {
	table, root, _ := auditCut(t)
	table.Results[16] = "Wait" // first row suggests a refutation, a later class disagrees with the definition
	var report ObligationReport
	err := inspectClaim(table, root, auditClaim(t, `bad(x Seen) { choose(x) == Deny }`), &report)
	if err == nil || !strings.Contains(err.Error(), "disagrees with solved row 16") || report.Input != nil {
		t.Fatalf("inconsistent decision: %+v: %v", report, err)
	}
}

func TestConfirmClaimChecksExactGroundInstance(t *testing.T) {
	table, root, _ := auditCut(t)
	claim := auditClaim(t, `normal(x Seen) requires x.logged {
  match choose(x) { Wait => false; Allow => false; Deny => true }
}`)
	row := map[string]bool{"a": false, "b": false, "logged": true, "c": false, "d": false}
	if err := confirmClaim(table, root, claim, row, "Allow", "true"); err == nil {
		t.Fatal("confirmed the wrong constructor even though both give false")
	}
	row["logged"] = false
	if err := confirmClaim(table, root, claim, row, "Wait", "true"); err == nil {
		t.Fatal("confirmed a row outside requires")
	}
	row["logged"], row["d"] = true, true
	if err := confirmClaim(table, root, claim, row, "Deny", "true"); err == nil {
		t.Fatal("confirmed a true predicate")
	}
}
