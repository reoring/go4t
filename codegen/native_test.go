package codegen

import (
	"bytes"
	"fmt"
	goast "go/ast"
	goparser "go/parser"
	"go/token"
	gotypes "go/types"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/native"
	"github.com/reoring/go4t/internal/synth"
	"github.com/reoring/go4t/parser"
)

func checkedNativeStage(t *testing.T, source string) native.Stage {
	t.Helper()
	table, err := synth.Analyze(source)
	if err != nil {
		t.Fatal(err)
	}
	checked, err := synth.Emit(table)
	if err != nil {
		t.Fatal(err)
	}
	file, err := parser.Parse(string(checked))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range file.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok {
			result := fn.Ret.(*ast.TypeName).Name
			s := native.Stage{
				Alias: fn.Name, Target: fn.Name, Record: fn.Params[0].Type.(*ast.TypeName).Name,
				Result: result, Outcomes: table.Domains[result], Source: checked, Root: fn.Body.Result,
			}
			for _, axis := range table.Axes {
				s.Axes = append(s.Axes, axis.Field)
			}
			return s
		}
	}
	t.Fatal("no checked stage function")
	return native.Stage{}
}

func TestGenerateNativeComposed(t *testing.T) {
	gate := checkedNativeStage(t, `package eligibility
type Gate = { branch: Bool, enabled: Bool }
synth func keep(g Gate) Bool
law existing(g Gate) requires g.branch { keep(g) == true }
law requested(g Gate) requires !g.branch { keep(g) == g.enabled }
law overlap(g Gate) requires g.enabled { keep(g) == true }
`)
	gate.Facts = []native.Expr{{Text: "x.branch"}, {Text: "x.mode == flags.ModeDir"}}
	entry := checkedNativeStage(t, `package policy
type Facts = { failed: Bool, keep: Bool, branch: Bool }
type Action = Start | Wait | Maintain | Fail
synth func next(o Facts) Action
law failure(o Facts) requires o.failed { next(o) == Fail }
law waiting(o Facts) requires !o.failed && !o.keep { next(o) == Wait }
law present(o Facts) requires !o.failed && o.keep && o.branch { next(o) == Maintain }
law absent(o Facts) requires !o.failed && o.keep && !o.branch { next(o) == Start }
`)
	entry.Facts = []native.Expr{{Text: `x.failure != ""`}, {From: true}, {}}
	pkg := gotypes.NewPackage("policy", "main")
	p := native.Plan{
		Ref: &native.Reference{Package: pkg, Name: "decide"}, Stages: []native.Stage{gate, entry},
		InputType: "observation", OutputType: "plan", Imports: map[string]string{"flags": "os", "bits": "io/fs"},
		Yields: map[string]native.Expr{
			"Fail":     {Text: `plan{kind: bits.ModeIrregular, reason: x.failure, pin: false}`},
			"Wait":     {Text: `plan{kind: bits.ModeTemporary, reason: "pending", pin: false}`},
			"Start":    {Text: `plan{kind: bits.ModeExclusive, reason: "", pin: false}`},
			"Maintain": {Text: `plan{kind: bits.ModeDir, reason: "", pin: true}`},
		},
	}
	p.Stages[0].Alias = "eligible"
	generate := func(p *native.Plan) native.Candidate {
		t.Helper()
		c, err := GenerateNative(p)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	// Occupy the first choice and compile both the renamed core and an
	// independently generated replacement for a similarly named target.
	occupied := generate(&p).Cores[0]
	pkg.Scope().Insert(gotypes.NewVar(token.NoPos, pkg, occupied, gotypes.Typ[gotypes.Int]))
	candidate, again := generate(&p), generate(&p)
	if !bytes.Equal(candidate.Source, again.Source) || !slices.Equal(candidate.Cores, again.Cores) {
		t.Fatal("nondeterministic native candidate")
	}
	file, err := goparser.ParseFile(token.NewFileSet(), "candidate.go", candidate.Source, goparser.ParseComments)
	if err != nil || !goast.IsGenerated(file) {
		t.Fatalf("expected a generated Go file: %v\n%s", err, candidate.Source)
	}
	// This pure projection has no observable side effects with which to
	// count evaluations. Check that only one raw read feeds the two stages.
	reads := 0
	goast.Inspect(file, func(n goast.Node) bool {
		if sel, ok := n.(*goast.SelectorExpr); ok && sel.Sel.Name == "branch" {
			if id, ok := sel.X.(*goast.Ident); ok && id.Name == "x" {
				reads++
			}
		}
		return true
	})
	if reads != 1 {
		t.Fatalf("shared branch projection read %d times\n%s", reads, candidate.Source)
	}
	direct := generate(&native.Plan{
		Ref: &native.Reference{Package: pkg, Name: "decide_2"}, Stages: []native.Stage{gate},
		InputType: "observation", OutputType: "bool", Imports: map[string]string{"flags": "os"},
	})
	gate.Facts = []native.Expr{{Text: `x == "manual"`}, {Text: `x == "auto"`}}
	mapped := generate(&native.Plan{
		Ref: &native.Reference{Package: pkg, Name: "classify"}, Stages: []native.Stage{gate},
		InputType: "reason", OutputType: "reason",
		Yields: map[string]native.Expr{"false": {Text: `"ignored"`}, "true": {Text: `"accepted"`}},
	})
	consumer := fmt.Sprintf(`package main
import (
    "fmt"
    "io/fs"
    "testing"
)
type reason string
type observation struct { branch bool; mode fs.FileMode; failure reason }
type plan struct { kind fs.FileMode; reason reason; pin bool }
var %s int
var result plan
var allowed bool
var tag reason
func main() {
    for _, tc := range []struct { branch bool; mode fs.FileMode; keep bool; label string; want plan }{
        {false, 0, false, "Wait", plan{fs.ModeTemporary, "pending", false}},
        {false, fs.ModeDir, true, "Start", plan{fs.ModeExclusive, "", false}},
        {true, 0, true, "Maintain", plan{fs.ModeDir, "", true}},
        {true, fs.ModeDir, true, "Maintain", plan{fs.ModeDir, "", true}},
    } {
        for _, failure := range []reason{"", "offline", "unavailable"} {
            x := observation{tc.branch, tc.mode, failure}
            label, want := tc.label, tc.want
            if failure != "" { label, want = "Fail", plan{fs.ModeIrregular, failure, false} }
            if got := %s(failure != "", tc.keep, tc.branch); got != label {
                fmt.Println("constructor", x, got, label)
            }
            if n := testing.AllocsPerRun(100, func() { result = decide(x) }); n != 0 || result != want {
                fmt.Println("composed", x, result, want, n)
            }
            if n := testing.AllocsPerRun(100, func() { allowed = decide_2(x) }); n != 0 || allowed != tc.keep {
                fmt.Println("direct Bool", x, allowed, tc.keep, n)
            }
        }
    }
    for _, tc := range []struct { x, want reason }{{"manual", "accepted"}, {"auto", "accepted"}, {"other", "ignored"}} {
        if n := testing.AllocsPerRun(100, func() { tag = classify(tc.x) }); n != 0 || tag != tc.want {
            fmt.Println("mapped Bool", tc.x, tag, tc.want, n)
        }
    }
    fmt.Println("ok")
}
`, occupied, candidate.Cores[1])
	out := runGeneratedModules(t, map[string][]byte{
		"candidate.go": candidate.Source, "direct.go": direct.Source, "mapped.go": mapped.Source, "main.go": []byte(consumer),
	})
	if out != "ok\n" {
		t.Fatalf("native decisions or allocations:\n%s", out)
	}
}

func TestGenerateNativeRejectsMalformedStage(t *testing.T) {
	for _, tc := range []struct {
		name, expr, want string
		change           func(*native.Plan)
	}{
		{"shadowed builtin", "Yes", `shadowed Go builtin "string"`, func(p *native.Plan) {
			pkg := p.Ref.Package
			pkg.Scope().Insert(gotypes.NewVar(token.NoPos, pkg, "string", gotypes.Typ[gotypes.Int]))
		}},
		{"unknown leaf", "Maybe", "declared result constructor", nil},
		{"wrong leaf", "false", "unexpected Bool leaf", nil},
		{"not a decision", "!o.ready", "unsupported decision expression", nil},
		{"unknown field", "match o.other { false => No | true => Yes }", "declared Bool axis", nil},
		{"nonlocal field", "match o.nested.ready { false => No | true => Yes }", "direct projection", nil},
		{"missing branch", "match o.ready { false => No }", "two Bool match arms", nil},
		{"duplicate branch", "match o.ready { true => No | true => Yes }", "missing or duplicate Bool branch", nil},
		{"wildcard", "match o.ready { true => Yes | _ => No }", "unguarded Bool patterns", nil},
		{"guard", "match o.ready { true if o.ready => Yes | false => No }", "unguarded Bool patterns", nil},
		{"missing fact", "Yes", "one fact per axis", func(p *native.Plan) { p.Stages[0].Facts = nil }},
		{"unavailable link", "Yes", "no available upstream Bool", func(p *native.Plan) { p.Stages[0].Facts[0].From = true }},
		{"missing unreachable yield", "Yes", "missing result expression for No", func(p *native.Plan) { delete(p.Yields, "No") }},
		{"extra yield", "Yes", "unexpected result mapping", func(p *native.Plan) { p.Yields["Maybe"] = native.Expr{Text: "false"} }},
		{"bad upstream", "Yes", "upstream result must be Bool", func(p *native.Plan) { p.Stages = append(p.Stages, p.Stages[0]) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := parser.ParseExpr(tc.expr, ast.Pos{Line: 1, Col: 1})
			if err != nil {
				t.Fatal(err)
			}
			p := native.Plan{
				Ref:       &native.Reference{Package: gotypes.NewPackage("policy", "policy"), Name: "decide"},
				InputType: "observation", OutputType: "bool",
				Stages: []native.Stage{{
					Alias: "choose", Target: "choose", Record: "Facts", Axes: []string{"ready"}, Facts: []native.Expr{{}},
					Result: "Answer", Outcomes: []string{"No", "Yes"}, Root: root,
				}},
				Yields: map[string]native.Expr{"No": {Text: "false"}, "Yes": {Text: "true"}},
			}
			if tc.change != nil {
				tc.change(&p)
			}
			got, err := GenerateNative(&p)
			if err == nil || !strings.Contains(err.Error(), tc.want) || got.Source != nil || got.Cores != nil {
				t.Fatalf("got %v, %v; want no candidate and %q", got, err, tc.want)
			}
		})
	}
}
