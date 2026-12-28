package codegen

import (
	"fmt"
	goparser "go/parser"
	"go/token"
	gotypes "go/types"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/native"
	"github.com/reoring/go4t/parser"
)

// Exercise the checked expression shape directly, independent of whether
// the planner would prefer a flat tree for such a small decision.
func nativeCutPlan(t *testing.T, expr string) *native.Plan {
	t.Helper()
	root, err := parser.ParseExpr(expr, ast.Pos{Line: 1, Col: 1})
	if err != nil {
		t.Fatal(err)
	}
	axes := []string{"revoked", "fault", "replaced", "ready", "connected", "retry", "logged"}
	return &native.Plan{
		Ref:       &native.Reference{Package: gotypes.NewPackage("policy", "main"), Name: "decide"},
		InputType: "observation", OutputType: "plan",
		Stages: []native.Stage{{
			Alias: "choose", Target: "choose", Record: "Seen", Axes: axes, Facts: make([]native.Expr, len(axes)),
			Result: "Action", Outcomes: []string{"Withdraw", "Publish", "Preserve", "Wait"}, Root: root,
		}},
		Yields: map[string]native.Expr{
			"Withdraw": {Text: "plan{0, x.logged}"}, "Publish": {Text: "plan{1, x.logged}"},
			"Preserve": {Text: "plan{2, x.logged}"}, "Wait": {Text: "plan{3, x.logged}"},
		},
	}
}

func TestGenerateNativeCut(t *testing.T) {
	generate := func(p *native.Plan) native.Candidate {
		t.Helper()
		c, err := GenerateNative(p)
		if err != nil {
			t.Fatal(err)
		}
		file, err := goparser.ParseFile(token.NewFileSet(), "candidate.go", c.Source, goparser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		if len(c.Cores) != 1 || len(file.Decls) != 2 || len(file.Imports) != 0 {
			t.Fatalf("expected only a scalar core and wrapper, without dependencies:\n%s", c.Source)
		}
		return c
	}
	action := generate(nativeCutPlan(t, `match (match o.revoked {
		true => true
		| false => match o.fault {
			false => match o.replaced { true => true | false => false }
			| true => true
		}
	}) {
		true => Withdraw
		| false => match o.ready {
			false => match o.connected { true => Preserve | false => Wait }
			| true => Publish
		}
	}`))
	// Asymmetric selector with nested trees in both continuations. Vary the
	// arm order independently at each level, including the computed split.
	p := nativeCutPlan(t, `match (match o.revoked {
		false => match o.fault { true => true | false => false }
		| true => match o.replaced { false => true | true => false }
	}) {
		false => match o.ready {
			true => true
			| false => match o.connected { false => false | true => true }
		}
		| true => match o.ready {
			false => false
			| true => match o.connected { true => false | false => true }
		}
	}`)
	p.Ref.Name, p.OutputType, p.Yields = "allow", "bool", nil
	p.Stages[0].Result, p.Stages[0].Outcomes = "Bool", []string{"false", "true"}
	allowed := generate(p)
	consumer := fmt.Sprintf(`package main
import (
    "fmt"
    "testing"
)
type observation struct { revoked, fault, replaced, ready, connected, retry, logged bool }
type plan struct { action int; logged bool }
var result plan
var ok bool
func main() {
    for row := 0; row < 128; row++ {
        x := observation{row&64 != 0, row&32 != 0, row&16 != 0, row&8 != 0, row&4 != 0, row&2 != 0, row&1 != 0}
        label, want := "Wait", plan{3, x.logged}
        switch {
        case x.revoked || x.fault || x.replaced: label, want.action = "Withdraw", 0
        case x.ready: label, want.action = "Publish", 1
        case x.connected: label, want.action = "Preserve", 2
        }
        permit := x.ready || x.connected
        if x.revoked && !x.replaced || !x.revoked && x.fault { permit = x.ready && !x.connected }
        a := %s(x.revoked, x.fault, x.replaced, x.ready, x.connected, x.retry, x.logged)
        b := %s(x.revoked, x.fault, x.replaced, x.ready, x.connected, x.retry, x.logged)
        if a != label || b != permit { fmt.Println("cores", x, a, label, b, permit) }
        n := testing.AllocsPerRun(100, func() { result = decide(x); ok = allow(x) })
        if n != 0 || result != want || ok != permit { fmt.Println("wrappers", x, result, want, ok, permit, n) }
    }
    fmt.Println("ok")
}
`, action.Cores[0], allowed.Cores[0])
	out := runGeneratedModules(t, map[string][]byte{
		"decision.go": action.Source, "allowed.go": allowed.Source, "main.go": []byte(consumer),
	})
	if out != "ok\n" {
		t.Fatalf("native cut decisions or allocations:\n%s", out)
	}
}

func TestGenerateNativeRejectsMalformedCut(t *testing.T) {
	const gate = `match o.revoked { false => false | true => true }`
	selector := func(expr string) string { return `match (` + expr + `) { true => Withdraw | false => Wait }` }
	branches := func(arms string) string { return `match (` + gate + `) { ` + arms + ` }` }
	for _, tc := range []struct {
		name, expr, want string
		change           func(*native.Plan)
	}{
		{"undeclared axis", selector(`match o.unknown { true => true | false => false }`), "declared Bool axis", nil},
		{"indirect axis", selector(`match o.other.fault { true => true | false => false }`), "direct projection", nil},
		{"wrong selector receiver", selector(`match o.fault { true => true | false => match x.ready { false => true | true => false } }`), "direct projection", nil},
		{"wrong result receiver", branches(`true => Wait | false => match x.ready { true => Publish | false => Wait }`), "direct projection", nil},
		{"constructor in selector", selector(`match o.fault { true => true | false => Withdraw }`), "Bool selector leaf", nil},
		{"not a selector tree", selector(`match o.fault { true => !o.revoked | false => false }`), "unsupported decision expression", nil},
		{"missing selector arm", selector(`match o.fault { true => true }`), "two Bool match arms", nil},
		{"duplicate selector arm", selector(`match o.fault { false => true | false => false }`), "missing or duplicate Bool branch", nil},
		{"guarded selector", selector(`match o.fault { true if o.ready => true | false => false }`), "unguarded Bool patterns", nil},
		{"non-Bool selector pattern", selector(`match o.fault { 0 => true | 1 => false }`), "expected Bool patterns", nil},
		{"missing cut arm", branches(`true => Publish`), "two Bool match arms", nil},
		{"duplicate cut arm", branches(`true => Wait | true => Publish`), "missing or duplicate Bool branch", nil},
		{"wildcard cut", branches(`true => Withdraw | _ => Wait`), "unguarded Bool patterns", nil},
		{"wrong cut result", branches(`true => false | false => Wait`), "unexpected Bool leaf", nil},
		{"cut inside selector", selector(`match (` + gate + `) { true => false | false => true }`), "declared Bool axis", nil},
		{"cut inside result", branches(`false => Wait | true => ` + selector(gate)), "declared Bool axis", nil},
		{"cut under field", `match o.fault { true => Wait | false => ` + selector(gate) + ` }`, "declared Bool axis", nil},
		{"shadowed selector literal", selector(gate), `shadowed Go builtin "true"`, func(p *native.Plan) {
			pkg := p.Ref.Package
			pkg.Scope().Insert(gotypes.NewVar(token.NoPos, pkg, "true", gotypes.Typ[gotypes.Bool]))
		}},
		{"explicit stages", selector(gate), "cut requires a single stage", func(p *native.Plan) {
			p.Stages = append(p.Stages, p.Stages[0])
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := nativeCutPlan(t, tc.expr)
			if tc.change != nil {
				tc.change(p)
			}
			got, err := GenerateNative(p)
			if err == nil || !strings.Contains(err.Error(), tc.want) || got.Source != nil || got.Cores != nil {
				t.Fatalf("got %v, %v; want no candidate and %q", got, err, tc.want)
			}
		})
	}
}
