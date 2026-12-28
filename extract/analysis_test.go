package extract_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"github.com/reoring/go4t/extract"
)

func TestOriginalRejectsImpureHelpers(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "roots.go", `package policy
func mutate(flag bool) bool { if flag { return true }; return write() }
func read() bool { return observe() }
func alias(x input) bool { return inspect(x) }
func indirect() bool { return invoke() }
func recursive() bool { return cycle() }
`)
	write(t, dir, "helpers.go", `package policy
var state bool
var callback = observe
type input struct { ok bool; ptr *bool }
func write() bool { state = true; return true }
func observe() bool { return state }
func inspect(x input) bool { return x.ok && x.ptr != nil }
func invoke() bool { return callback() }
func cycle() bool { return recursive() }
`)
	pkg, err := extract.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for name, reason := range map[string]string{
		"mutate":    "assignment to nonlocal variable state",
		"read":      "read of nonlocal variable state",
		"alias":     "input.ptr",
		"indirect":  "indirect call to callback",
		"recursive": "recursive call to recursive",
	} {
		t.Run(name, func(t *testing.T) {
			files, err := pkg.Original(name)
			if files != nil || err == nil || !strings.Contains(err.Error(), "helpers.go:") || !strings.Contains(err.Error(), reason) {
				t.Fatalf("isolation: got %v, %v; want %q in helper", files, err, reason)
			}
			if src, emitErr := pkg.Function(name); src != nil || emitErr == nil || emitErr.Error() != err.Error() {
				t.Fatalf("extraction: got %s, %v; want %v", src, emitErr, err)
			}
		})
	}
}

func TestOriginalIndependentOfRepresentation(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "decision.go", `package policy
var state int64
func decide(n int64) bool {
	state := n
	switch state {
	default: return double(state) == limit
	case 0: return false
	}
	println("unreachable")
	return false
}
`)
	write(t, dir, "math.go", `package policy
const limit = 8
func double(n int64) int64 { return n << 1 }
func unrelated() int64 { state++; return state }
`)
	pkg, err := extract.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	rejectLoaded(t, pkg, "decide", "math.go:", "unsupported binary operation <<")
	files, err := pkg.Original("decide")
	if err != nil {
		t.Fatal(err)
	}
	// Check the retained source as standalone Go, without a go4t candidate.
	fset := token.NewFileSet()
	var syntax []*ast.File
	for name, source := range files {
		file, err := parser.ParseFile(fset, name, source, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		syntax = append(syntax, file)
	}
	isolated, err := new(types.Config).Check("policy", fset, syntax, nil)
	if err != nil {
		t.Fatal(err)
	}
	scope := isolated.Scope()
	if scope.Lookup("decide") == nil || scope.Lookup("double") == nil || scope.Lookup("unrelated") != nil || scope.Lookup("state") != nil {
		t.Fatalf("wrong isolated dependencies: %v", scope.Names())
	}
}
