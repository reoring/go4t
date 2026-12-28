package verification

import (
	"bytes"
	"context"
	"encoding/json"
	goast "go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/extract"
	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/native"
	"github.com/reoring/go4t/internal/nativebind"
	"github.com/reoring/go4t/verify"
)

func TestNativeProjectionChecksEmittedRows(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOFLAGS", "")
	dir := t.TempDir()
	for name, text := range map[string]string{
		"go.mod": "module example.org/probe\n\ngo 1.22\n",
		"phase/phase.go": `package phase
type Kind string
const Ready Kind = "ready"
`,
		"decision.go": `package decision
import ph "example.org/probe/phase"
type observation struct { left, right, full bool; phase ph.Kind }
func decide(in observation) bool { return false }
`,
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var session extract.Session
	ref, err := session.NativeReference(dir, "decide")
	if err != nil {
		t.Fatal(err)
	}
	// Neither decision reads its parameters. Full reaches the first core but
	// is absent from the second one's vector, despite the upstream edge.
	p := &native.Plan{
		Ref: ref,
		Stages: []native.Stage{
			{Alias: "prior", Target: "keep", Record: "Prior", Axes: []string{"full", "left"},
				Result: "Bool", Outcomes: []string{"false", "true"}, Root: &ast.BoolLit{}},
			{Alias: "next", Target: "next", Record: "Facts", Axes: []string{"allowed", "left", "right", "notReady"},
				Facts:  []native.Expr{{From: true}, {}, {}, {Text: `x.phase != "ready"`}},
				Result: "Bool", Outcomes: []string{"false", "true"}, Root: &ast.BoolLit{}},
		},
		Projection: []contract.Projection{
			{ID: "retained", Stage: "prior", Preserve: "x.full"},
			{ID: "lost", Stage: "next", Preserve: "x.full"},
			{ID: "encoded", Stage: "next", Preserve: "x.phase == ph.Ready"},
			{ID: "literal", Stage: "next", Fact: "notReady", Expect: "x.phase == ph.Ready"},
			{ID: "constant", Stage: "next", Fact: "allowed", Expect: "false"},
			{ID: "first", Stage: "prior", Preserve: "x.full && x.right"},
		},
	}
	if err := nativebind.Bind(p); err != nil {
		t.Fatal(err)
	}
	d, err := nativebind.Domain(p, []byte(`{"x.phase":["other","ready"]}`), 16)
	if err != nil {
		t.Fatal(err)
	}
	if err := nativebind.CheckProjectionBudget(p, d.Expected); err != nil {
		t.Fatal(err)
	}
	candidate, err := codegen.GenerateNative(p)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	r, err := CompareRaw(ctx, p, d, candidate)
	if err != nil || r.Verdict != verify.Exhaustive || r.Checked != 16 || r.Covered["prior"] != 4 || r.Covered["next"] != 8 || len(r.Projection) != len(p.Projection) {
		t.Fatalf("independent raw result: %+v, %v", r, err)
	}
	for _, i := range []int{0, 2, 4} {
		c := r.Projection[i]
		trueCount := uint64(8)
		if i == 4 {
			trueCount = 0
		}
		if c.ID != p.Projection[i].ID || c.Verdict != verify.Exhaustive || c.Checked != 16 || c.True != trueCount || c.False != 16-trueCount {
			t.Errorf("projection %d: %+v", i, c)
		}
	}
	row := map[string]bool{"allowed": false, "left": false, "right": false, "notReady": true}
	inputs := []any{
		map[string]any{"left": false, "right": false, "full": false, "phase": "other"},
		map[string]any{"left": false, "right": false, "full": true, "phase": "other"},
	}
	lost := r.Projection[1]
	if lost.ID != "lost" || lost.Verdict != verify.Counterexample || lost.Checked != 3 || lost.True != 1 || lost.False != 2 || lost.Want != false || lost.Got != true ||
		!reflect.DeepEqual(lost.Inputs, inputs) || !reflect.DeepEqual(lost.Row, row) || !slices.Equal(lost.Paths, []string{"x.full"}) {
		t.Fatalf("expected first full collision: %+v", lost)
	}
	inverse := r.Projection[3]
	if inverse.ID != "literal" || inverse.Verdict != verify.Counterexample || inverse.Checked != 1 || inverse.True != 0 || inverse.False != 1 || inverse.Want != false || inverse.Got != true ||
		!reflect.DeepEqual(inverse.Inputs, inputs[:1]) || !reflect.DeepEqual(inverse.Row, row) || len(inverse.Paths) != 0 {
		t.Fatalf("inverse fact: %+v", inverse)
	}

	// Ordinals 2 and 3 share a row and observation. At ordinal 6 the first
	// representative must still be 2, not 3 (which differs in phase too).
	first := r.Projection[5]
	if first.Verdict != verify.Counterexample || first.Checked != 7 || len(first.Inputs) != 2 ||
		!reflect.DeepEqual(first.Inputs[0], inputs[1]) || !slices.Equal(first.Paths, []string{"x.right"}) {
		t.Fatalf("lost first representative: %+v", first)
	}

	// Swap only the two unused arguments, not their bindings or either core.
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, "candidate.go", candidate.Source, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	goast.Inspect(file, func(n goast.Node) bool {
		if call, ok := n.(*goast.CallExpr); ok {
			if id, ok := call.Fun.(*goast.Ident); ok && id.Name == candidate.Cores[1] {
				call.Args[1], call.Args[2] = call.Args[2], call.Args[1]
			}
		}
		return true
	})
	var buf bytes.Buffer
	if err := printer.Fprint(&buf, set, file); err != nil {
		t.Fatal(err)
	}
	candidate.Source = buf.Bytes()
	if r, err := CompareRaw(ctx, p, d, candidate); err == nil || !strings.Contains(err.Error(), "native projection probe: row differs for next") || r.Verdict.Success() {
		t.Fatalf("accepted swapped core arguments: %+v, %v", r, err)
	}

	p.Stages[1].Root = &ast.BoolLit{Value: true}
	wrong, err := codegen.GenerateNative(p)
	if err != nil {
		t.Fatal(err)
	}
	r, err = CompareRaw(ctx, p, d, wrong)
	if err != nil || r.Verdict != verify.Counterexample || r.Checked != 1 || len(r.Projection) != len(p.Projection) || r.Projection[3].Verdict != verify.Counterexample || r.Projection[1].Verdict != verify.Bounded || r.Projection[1].Checked != 1 {
		t.Fatalf("partial projection work after raw mismatch: %+v, %v", r, err)
	}
}

func TestNativeProjectionRejectsBadEvidence(t *testing.T) {
	p := &native.Plan{
		Stages:     []native.Stage{{Alias: "next", Axes: []string{"ready"}}},
		Projection: []contract.Projection{{ID: "kept", Stage: "next", Preserve: "x"}},
	}
	d := native.Domain{Expected: 2, Axes: []native.Axis{{Path: "x", Values: []json.RawMessage{[]byte("false"), []byte("true")}}}}
	const good = `{"verdict":"EXHAUSTIVE","checked":2,"covered":{"next":1},"projection":[{"id":"kept","stage":"next","verdict":"COUNTEREXAMPLE","checked":2,"true":1,"false":1,"row":{"ready":false},"first":0,"inputs":[false,true],"want":false,"got":true}]}`
	path := filepath.Join(t.TempDir(), "evidence")
	read := func(data string) (native.RawEvidence, error) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		w, err := rawEvidence(path, p.Stages, d.Expected)
		if err != nil {
			return native.RawEvidence{}, err
		}
		return w.validate(p, d)
	}
	if r, err := read(good); err != nil || len(r.Projection) != 1 || !slices.Equal(r.Projection[0].Paths, []string{"x"}) {
		t.Fatalf("scalar collision: %+v, %v", r, err)
	}
	for _, change := range [][2]string{
		{`"kept"`, `"other"`}, {`"stage":"next"`, `"stage":"Next"`},
		{`"next":1`, `"next":2`}, {`"ready":false`, `"unknown":false`},
		{`"true":1`, `"true":0`}, {`"false":1`, `"false":18446744073709551615`},
		{`"true":1,`, ``}, {`"first":0`, `"first":1`}, {`"first":0,`, ``},
		{`[false,true]`, `[false,false]`}, {`[false,true]`, `[true,false]`}, {`[false,true]`, `[true]`},
		{`"got":true`, `"got":false`}, {`"got":true`, `"got":null`}, {`"got":true`, `"got":false,"got":true`},
		{`"row"`, `"Row"`}, {`"COUNTEREXAMPLE"`, `"EXHAUSTIVE"`},
	} {
		data := strings.Replace(good, change[0], change[1], 1)
		if r, err := read(data); err == nil || r.Verdict.Success() {
			t.Errorf("accepted altered evidence %s: %+v, %v", data, r, err)
		}
	}
}
