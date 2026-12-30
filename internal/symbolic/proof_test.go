package symbolic

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/parser"
)

func proofModel(t *testing.T, source, target, allowed string) *Model {
	t.Helper()
	m, err := load(context.Background(), Request{Files: map[string][]byte{"model.gt": []byte(source)}, Target: target, Allowed: allowed})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func requireCertificate(t *testing.T, m *Model, region string) Proof {
	t.Helper()
	ctx := context.Background()
	p := certify(ctx, m, region)
	if !p.Complete() || p.Region != region || p.Reason != "" {
		t.Fatalf("certificate: %+v", p)
	}
	again := recheckProof(ctx, m, region, p.Source)
	if !again.Complete() || again.Branches != p.Branches || !bytes.Equal(again.Source, p.Source) {
		t.Fatalf("independent recheck: %+v", again)
	}
	return p
}

func TestSymbolicCertificateBindsClaim(t *testing.T) {
	// All of the alternate claims hold. The checker alone cannot identify
	// which of them the caller selected, or detect a redundant premise.
	const model = `package claim

type State = Snapshot{n: Int, other: Int, ready: Bool}
type Event = Some | None
func initial() State { Snapshot(0, 0, false) }
func step(q State, a Event) State { q }
func head(q State) Bool { !q.ready }
func alternate(q State) Bool { true }
func _symRegion(q State) Bool { false }
law _sym_Base() { true }
`
	ctx := context.Background()
	m := proofModel(t, model, "head", "")
	const region = `head(s) && s.n == 0`
	p := requireCertificate(t, m, region)
	if len(m.Modules[len(m.Modules)-1].Files) != 1 || m.Program.Laws[newCertificate(m).names[0]] != nil {
		t.Fatal("certificate changed the original module")
	}
	for _, changed := range []string{"head(s)", "head(s) && s.other == 0", "head(s) && s.n == 1"} {
		if got := recheckProof(ctx, m, changed, p.Source); got.Source != nil || got.Reason == "" {
			t.Fatalf("accepted a different region %q: %+v", changed, got)
		}
	}
	for _, invalid := range []string{"true", "alternate(s)", "head(s) || true", "head(s) }\nlaw extra() { true"} {
		if got := certify(ctx, m, invalid); got.Source != nil || got.Reason == "" {
			t.Fatalf("accepted invalid region %q: %+v", invalid, got)
		}
	}
	for _, tc := range []struct {
		name string
		edit func([]ast.Decl)
	}{
		{"unrelated base", func(ds []ast.Decl) { ds[1].(*ast.LawDecl).LHS = &ast.BoolLit{Value: true} }},
		{"extra premise", func(ds []ast.Decl) {
			law := ds[3].(*ast.LawDecl)
			law.Requires = &ast.Binary{Op: "&&", L: law.Requires, R: &ast.BoolLit{Value: true}}
		}},
		{"self loop", func(ds []ast.Decl) {
			law := ds[3].(*ast.LawDecl)
			law.LHS.(*ast.Call).Args[0] = &ast.Ident{Name: law.Params[0].Name}
		}},
		{"different target", func(ds []ast.Decl) { ds[5].(*ast.LawDecl).LHS.(*ast.Call).Fn = &ast.Ident{Name: "alternate"} }},
		{"different region", func(ds []ast.Decl) {
			body := ds[0].(*ast.FuncDecl).Body
			body.Result = body.Result.(*ast.Binary).L
		}},
		{"wildcard event", func(ds []ast.Decl) { ds[4].(*ast.ProofDecl).Body.(*ast.TMatch).Arms[1].Pat = &ast.PWild{} }},
		{"implicit search", func(ds []ast.Decl) { ds[4].(*ast.ProofDecl).Body.(*ast.TMatch).Arms[0].Body = &ast.TAuto{} }},
		{"sample", func(ds []ast.Decl) { ds[2].(*ast.ProofDecl).Body = &ast.TSample{Count: 1} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file, err := parser.Parse(string(p.Source))
			if err != nil {
				t.Fatal(err)
			}
			tc.edit(file.Decls)
			if got := recheckProof(ctx, m, region, format.File(file)); got.Source != nil || !strings.HasPrefix(got.Reason, "invalid certificate:") {
				t.Fatalf("changed certificate was not rejected by binding: %+v", got)
			}
		})
	}
	withHelper := append(bytes.Clone(p.Source), "\nfunc unexpected() Bool { true }\n"...)
	if got := recheckProof(ctx, m, region, withHelper); got.Source != nil || got.Reason == "" {
		t.Fatalf("accepted an extra declaration: %+v", got)
	}
}

func TestSymbolicCertificateAllowedAndCancellation(t *testing.T) {
	const model = `package gate
type State = {blocked: Bool, bad: Bool}
type Event = Tick
func initial() State { State(false, false) }
func step(x State, a Event) State { if x.blocked { x{bad: true} } else { x{blocked: true} } }
func s(x State) Bool { !x.bad }
func e(x State, a Event) Bool { !x.blocked }
`
	const region = "s(s)"
	ctx := context.Background()
	m := proofModel(t, model, "s", "e")
	p := requireCertificate(t, m, region)
	all := proofModel(t, model, "s", "")
	if got := recheckProof(ctx, all, region, p.Source); got.Source != nil || got.Reason == "" {
		t.Fatalf("smuggled an input restriction: %+v", got)
	}
	if got := certify(ctx, all, region); got.Preservation != "UNKNOWN" || got.Source != nil {
		t.Fatalf("ungated transition was not rejected: %+v", got)
	}
	if got := certify(ctx, m, "s(s) && s.blocked"); got.Base != "UNKNOWN" || got.Source != nil {
		t.Fatalf("false initial region: %+v", got)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	for _, got := range []Proof{certify(canceled, m, region), recheckProof(canceled, m, region, p.Source)} {
		if got.Base != "BOUNDED" || got.Source != nil || got.Reason == "" {
			t.Fatalf("canceled proof: %+v", got)
		}
	}
}

func TestSymbolicCertificateMixedFields(t *testing.T) {
	const model = `package box
type Phase = Idle | Filled
type State = Box{phase: Phase, n: Int, next: Int, sent: Bool}
type Event = Fill | Move | Use
func initial() State { Box(Idle, 0, 0, false) }
func safe(x State) Bool { !x.sent || x.n == x.next }
func step(x State, a Event) State {
  match a {
    Fill => x{phase: Filled, next: x.n + 1, sent: false}
    Move => x{phase: Idle, n: x.n + 1, sent: false}
    Use => match x.phase {
      Idle => x
      Filled => x{phase: Idle, n: x.n + 1, sent: true}
    }
  }
}
`
	const region = `safe(s) && ((match s.phase { Idle => true | _ => false }) || s.n + 1 == s.next)`
	ctx := context.Background()
	m := proofModel(t, model, "safe", "")
	body, err := parser.ParseExpr(region, ast.Pos{Line: 1, Col: 1})
	if err != nil {
		t.Fatal(err)
	}
	draft := newCertificate(m).source(body)
	if got := recheckProof(ctx, m, region, draft); got.Preservation != "UNKNOWN" || got.Source != nil {
		t.Fatalf("recheck repaired a stuck proof: %+v", got)
	}
	p := requireCertificate(t, m, region)
	broken := strings.Replace(model, "Move => x{phase: Idle, ", "Move => x{", 1)
	mutant := proofModel(t, broken, "safe", "")
	if got := recheckProof(ctx, mutant, region, p.Source); got.Preservation == "PROVED" || got.Source != nil || got.Reason == "" {
		t.Fatalf("old proof accepted after removing cancellation: %+v", got)
	}
}
