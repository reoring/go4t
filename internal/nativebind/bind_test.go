package nativebind_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"reflect"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/native"
	"github.com/reoring/go4t/internal/nativebind"
)

type bindingImports map[string]*types.Package

func (m bindingImports) Import(path string) (*types.Package, error) { return m[path], nil }

func bindingRef(t *testing.T, signature string) *native.Reference {
	t.Helper()
	files := token.NewFileSet()
	imports := bindingImports{}
	cfg := types.Config{Importer: imports}
	info := &types.Info{Types: make(map[ast.Expr]types.TypeAndValue), Uses: make(map[*ast.Ident]types.Object)}
	check := func(path, source string) (*types.Package, *ast.File) {
		t.Helper()
		file, err := parser.ParseFile(files, path+".go", source, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		pkg, err := cfg.Check(path, files, []*ast.File{file}, info)
		if err != nil {
			t.Fatal(err)
		}
		return pkg, file
	}
	phase, _ := check("fixture/phase", `package phase
		type Kind string
		const Ready Kind = "ready"
		const hidden Kind = "hidden"
		var Mutable Kind`)
	imports[phase.Path()] = phase
	pkg, file := check("fixture/policy", `package policy
		import ph "fixture/phase"
		type phaseAlias = ph.Kind
		type reason string
		type action uint8
		type flag bool
		const publish action = 1
		const waiting = "wait"
		var mutable bool
		type observation struct {
			ready bool
			phase ph.Kind
			head, retired, payload reason
			n uint64
			unused int
			marked flag
		}
		type plan struct { action action; message reason; pin bool }
		type other plan
		func decide`+signature)
	sig := pkg.Scope().Lookup("decide").Type().(*types.Signature)
	return &native.Reference{Package: pkg, Imports: map[string]*types.Package{"ph": phase},
		Decl: file.Decls[len(file.Decls)-1].(*ast.FuncDecl), Info: info, Fset: files,
		Input: sig.Params().At(0).Type(), Output: sig.Results().At(0).Type(), IntBits: 64}
}

func boolPlan(ref *native.Reference, fact string) *native.Plan {
	return &native.Plan{Ref: ref, Stages: []native.Stage{{
		Alias: "choose", Axes: []string{"ready"}, Facts: []native.Expr{{Text: fact}},
		Result: "Bool", Outcomes: []string{"false", "true"},
	}}}
}

func TestBindStageProjectionsAndPayload(t *testing.T) {
	ref := bindingRef(t, "(raw observation) plan { return plan{} }")
	p := boolPlan(ref, "")
	p.Stages[0].Axes = append(p.Stages[0].Axes, "eligible")
	p.Stages[0].Facts = append(p.Stages[0].Facts, native.Expr{Text: `ph.Ready == ((x.phase)) && (x.n != 0xffff_ffff_ffff_ffff)`})
	p.Stages = append(p.Stages, native.Stage{
		Alias: "next", Axes: []string{"keep", "same", "ready"},
		Facts:  []native.Expr{{From: true}, {Text: `!(x.head == "" || x.head != x.retired)`}, {Text: `(x).ready`}},
		Result: "Decision", Outcomes: []string{"Publish", "Wait"},
	})
	p.Yields = map[string]native.Expr{
		"Publish": {Text: `plan{action: publish, message: ((x.payload)),pin: true}`},
		"Wait":    {Text: `plan{pin:false, action:0, message:waiting}`},
	}
	if err := nativebind.Bind(p); err != nil {
		t.Fatal(err)
	}
	if p.InputType != "observation" || p.OutputType != "plan" || !reflect.DeepEqual(p.Imports, map[string]string{"ph": "fixture/phase"}) {
		t.Fatalf("signature: %s -> %s, imports %v", p.InputType, p.OutputType, p.Imports)
	}
	if p.Stages[0].Facts[0].Text != "x.ready" || p.Stages[1].Facts[2].Text != "x.ready" || !p.Stages[1].Facts[0].From {
		t.Fatalf("direct and upstream projections: %v", p.Stages)
	}
	if got := p.Yields["Publish"].Text; got != `plan{action: publish, message: x.payload, pin: true}` {
		t.Fatalf("lost payload: %s", got)
	}
	want := []native.Comparison{
		{Left: "x.phase", Literal: []byte(`"ready"`)},
		{Left: "x.n", Literal: []byte(`18446744073709551615`)},
		{Left: "x.head", Literal: []byte(`""`)},
		{Left: "x.head", Right: "x.retired"},
	}
	if !reflect.DeepEqual(p.Comparisons, want) || !reflect.DeepEqual(p.Unused, []string{"x.unused", "x.marked"}) {
		t.Fatalf("comparisons: %+v, unused: %v", p.Comparisons, p.Unused)
	}
}

func TestBindScalarAndNamedResults(t *testing.T) {
	p := boolPlan(bindingRef(t, "(raw ph.Kind) ph.Kind { return raw }"), `x != ""`)
	p.Yields = map[string]native.Expr{"false": {Text: "ph.Ready"}, "true": {Text: "x"}}
	if err := nativebind.Bind(p); err != nil {
		t.Fatal(err)
	}
	if p.InputType != "ph.Kind" || p.OutputType != "ph.Kind" || p.Imports["ph"] != "fixture/phase" || len(p.Comparisons) != 1 || p.Comparisons[0].Left != "x" {
		t.Fatalf("scalar binding: %+v", p)
	}
	p = boolPlan(bindingRef(t, "(raw phaseAlias) phaseAlias { return raw }"), `x != ""`)
	p.Yields = map[string]native.Expr{"false": {Text: `""`}, "true": {Text: "x"}}
	if err := nativebind.Bind(p); err != nil || p.InputType != "phaseAlias" || p.OutputType != "phaseAlias" || len(p.Imports) != 0 {
		t.Fatalf("local alias leaked a dependency: %+v, %v", p, err)
	}
	p = boolPlan(bindingRef(t, "(raw bool) bool { return raw }"), "!x")
	if err := nativebind.Bind(p); err != nil || len(p.Imports) != 0 || len(p.Yields) != 0 {
		t.Fatalf("direct Bool binding: %+v, %v", p, err)
	}
	p = boolPlan(bindingRef(t, "(raw bool) flag { return false }"), "x")
	if err := nativebind.Bind(p); err == nil {
		t.Fatal("silently converted Bool into a defined result type")
	}
	p.Yields = map[string]native.Expr{"true": {Text: "true"}, "false": {Text: "false"}}
	if err := nativebind.Bind(p); err != nil {
		t.Fatal(err)
	}
}

func TestBindRejectsUnsafeOrLossyFacts(t *testing.T) {
	ref := bindingRef(t, "(raw observation) bool { return raw.ready }")
	ref.IntBits = 32
	for _, text := range []string{
		"x.Ready", "raw.ready", "mutable", "x.phase", "x.marked", "x.phase == x.head",
		"x.phase == ph.Mutable", "x.phase == ph.hidden", "x.phase == phase.Ready",
		"x.n == 1 + 1", "x.unused == 2147483648", "x.n > 1", `x.head == "\xff"`,
		"bool(x.ready)", "x.head[0] == 1", "x.ready; panic(0)", "func() bool { return true }()",
	} {
		t.Run(text, func(t *testing.T) {
			if err := nativebind.Bind(boolPlan(ref, text)); err == nil {
				t.Fatalf("accepted %s", text)
			}
		})
	}
	p := boolPlan(ref, "")
	p.Stages[0].Axes[0] = "Ready"
	if err := nativebind.Bind(p); err == nil {
		t.Fatal("case folded an implicit field")
	}
	p = boolPlan(ref, "")
	p.Stages[0].Facts[0].From = true
	if err := nativebind.Bind(p); err == nil {
		t.Fatal("accepted an unbound stage input")
	}
	ref.Imports["x"] = ref.Imports["ph"]
	if err := nativebind.Bind(boolPlan(ref, "x.ready")); err == nil {
		t.Fatal("shadowed the Go import with the raw binder")
	}
	ref = bindingRef(t, "(raw observation) bool { return raw.ready }")
	ref.Package.Scope().Insert(types.NewVar(token.NoPos, ref.Package, "x", ref.Input))
	if err := nativebind.Bind(boolPlan(ref, "x.ready")); err == nil {
		t.Fatal("shadowed a package declaration with the raw binder")
	}
}

func TestBindRequiresTotalDistinctTypedYields(t *testing.T) {
	ref := bindingRef(t, "(raw observation) plan { return plan{} }")
	for _, text := range []string{
		`plan{0, "", true}`, `plan{action: 0, pin: true}`, `plan{action: 0, action: 1, message: "", pin: false}`,
		`plan{action: 256, message: "", pin: true}`, `plan{action: 0, message: x.phase, pin: true}`,
		`plan{action: 0, message: x.head, pin: !x.ready}`, `other{action: 0, message: "", pin: true}`,
		`plan{action: action(0), message: "", pin: true}`, `plan{action: 0, message: "", pin: true}; return plan{}`,
		`plan{pin: false, message: "wait", action: 0x1}`,
	} {
		p := boolPlan(ref, "")
		p.Yields = map[string]native.Expr{
			"false": {Text: `plan{action: publish, message: waiting, pin: false}`}, "true": {Text: text},
		}
		if err := nativebind.Bind(p); err == nil {
			t.Errorf("accepted yield %s", text)
		}
	}
	p := boolPlan(bindingRef(t, "(raw observation) action { return publish }"), "")
	p.Yields = map[string]native.Expr{"false": {Text: "publish"}}
	if err := nativebind.Bind(p); err == nil || !strings.Contains(err.Error(), "missing yield") {
		t.Fatalf("partial mapping: %v", err)
	}
	p.Yields["true"] = native.Expr{Text: "1"}
	if err := nativebind.Bind(p); err == nil || !strings.Contains(err.Error(), "same constant result") {
		t.Fatalf("aliased constants: %v", err)
	}
	p.Yields["unknown"] = native.Expr{Text: "2"}
	if err := nativebind.Bind(p); err == nil || !strings.Contains(err.Error(), "unknown yield") {
		t.Fatalf("unconsumed mapping: %v", err)
	}
}
