package synth

import (
	"errors"
	"maps"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/parser"
)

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
	if err := inspectClaim(table, root, positive, &report); err != nil || report.Premises != 2 || report.Input != nil {
		t.Fatalf("allowed: %+v: %v", report, err)
	}
	negative := auditClaim(t, `neverAllow(x Seen) requires x.logged && !x.a {
  match choose(x) { Wait => true; Allow => false; Deny => true }
}`)
	err := inspectClaim(table, root, negative, &report)
	var failure *Failure
	want := map[string]bool{"a": false, "b": true, "logged": true, "c": false, "d": false}
	if !errors.As(err, &failure) || failure.Phase != "obligations" || failure.Outcome != "COUNTEREXAMPLE" ||
		report.Premises != 8 || !maps.Equal(report.Input, want) || report.Actual != "Allow" || report.Expected != "Deny | Wait" {
		t.Fatalf("neverAllow: %+v: %v", report, err)
	}
	// A direct equation expects a constructor, not the truth of a predicate.
	law := auditClaim(t, `alwaysDeny(x Seen) requires !x.b { choose(x) == Deny }`)
	err = inspectClaim(table, root, law, &report)
	if !errors.As(err, &failure) || failure.Outcome != "COUNTEREXAMPLE" || report.Premises != 16 ||
		report.Actual != "Wait" || report.Expected != "Deny" || report.Input["logged"] {
		t.Fatalf("alwaysDeny: %+v: %v", report, err)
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
	}{
		{`agrees(y Flags) requires y.shown { check(y) == y.expected }`,
			map[string]bool{"ready": false, "shown": true, "expected": true, "extra": false}, "true", "false"},
		{`never(y Flags) requires !y.shown { !check(y) }`,
			map[string]bool{"ready": true, "shown": false, "expected": false, "extra": false}, "false", "true"},
	} {
		err := inspectClaim(table, root, auditClaim(t, tc.src), &report)
		var failure *Failure
		if !errors.As(err, &failure) || failure.Outcome != "COUNTEREXAMPLE" || report.Premises != 8 ||
			!maps.Equal(report.Input, tc.input) || report.Expected != tc.expected || report.Actual != tc.actual {
			t.Fatalf("%s: %+v: %v", tc.src, report, err)
		}
	}
}

func TestInspectClaimRejectsMalformedEvidence(t *testing.T) {
	table, root, _ := auditCut(t)
	for _, src := range []string{
		`bad(x Seen) requires x.logged && !x.logged { choose(x) == Deny }`,
		`bad(x Seen) requires x.missing { choose(x) == Deny }`,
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
