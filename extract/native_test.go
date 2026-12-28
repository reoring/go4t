package extract_test

import (
	"go/types"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/reoring/go4t/extract"
)

func nativeModule(t *testing.T) string {
	t.Helper()
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	dir := t.TempDir()
	write(t, dir, "go.mod", "module example.org/gate\n\ngo 1.22\n")
	return dir
}

func TestNativeReferencePrivateTypesAndImportIdentity(t *testing.T) {
	dir := nativeModule(t)
	if err := os.Mkdir(filepath.Join(dir, "values"), 0700); err != nil {
		t.Fatal(err)
	}
	const values = `package status
	type Phase string
	const Ready Phase = "ready"
	`
	write(t, dir, "values/status.go", values)
	model := write(t, dir, "model.go", `package gate
import sibling "example.org/gate/values"
type reason = string
type input struct { phase sibling.Phase; failure reason }
type action uint8
const publish action = 7
type plan struct { next action; why reason }
`)
	owner := write(t, dir, "decision.go", `package gate
import (
	v "example.org/gate/values"
	"strings"
)
//line virtual.go:123
func decide(observed input) plan {
	if observed.phase == v.Ready && strings.TrimSpace(observed.failure) == "" { return plan{next: publish} }
	return plan{why: observed.failure}
}
`)
	var session extract.Session
	pkg, err := session.Load(model)
	if err != nil {
		t.Fatal(err)
	}
	// The named uint8 result field has no ordinary extraction representation.
	if _, err := pkg.Function("decide"); err == nil {
		t.Fatal("ordinary extraction unexpectedly accepted the named uint8 field")
	}
	ref, err := session.NativeReference(model, "decide")
	if err != nil {
		t.Fatal(err)
	}
	if ref.Path != owner || ref.Dir != dir || ref.Info.Defs[ref.Decl.Name] != ref.Package.Scope().Lookup("decide") {
		t.Fatalf("lost physical declaration: %s in %s", ref.Path, ref.Dir)
	}
	if ref.Input != ref.Package.Scope().Lookup("input").Type() || ref.Output != ref.Package.Scope().Lookup("plan").Type() {
		t.Fatalf("lost private signature: %s -> %s", ref.Input, ref.Output)
	}
	if ref.Imports["sibling"] != nil || ref.Imports["status"] != nil || ref.Imports["strings"] == nil || ref.Imports["v"] == nil {
		t.Fatalf("wrong file scope: %v", ref.Imports)
	}
	phase := ref.Input.Underlying().(*types.Struct).Field(0).Type()
	if !types.Identical(phase, ref.Imports["v"].Scope().Lookup("Ready").Type()) {
		t.Fatal("imported constant and private field are from different type universes")
	}
	if err := extract.RecheckNative(ref); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "values/status.go", strings.Replace(values, `"ready"`, `"other"`, 1))
	if err := extract.RecheckNative(ref); err == nil {
		t.Fatal("accepted changed dependency with unchanged local files and signature")
	}
}

func TestNativeReferenceBuildDrift(t *testing.T) {
	dir := nativeModule(t)
	t.Setenv("GOFLAGS", "-tags=active")
	t.Setenv("GOOS", "linux")
	t.Setenv("GOARCH", "386")
	const src = "package gate\nfunc decide(x int) bool { return x == 1 }\n"
	write(t, dir, "decision.go", src)
	var session extract.Session
	ref, err := session.NativeReference(dir, "decide")
	if err != nil {
		t.Fatal(err)
	}
	if ref.IntBits != 32 || ref.Build["GOARCH"] != "386" || ref.Build["GOVERSION"] == "" {
		t.Fatalf("missing selected toolchain or int width: %+v, %d", ref.Build, ref.IntBits)
	}
	write(t, dir, "ignore.go", "//go:build !active\n\npackage gate\nfunc init() {}\n")
	write(t, dir, "decision_test.go", "package gate\nfunc broken() { missing() }\n")
	if err := extract.RecheckNative(ref); err != nil {
		t.Fatalf("non-selected files changed the snapshot: %v", err)
	}
	changed := func(what string) {
		t.Helper()
		if err := extract.RecheckNative(ref); err == nil {
			t.Fatalf("accepted %s drift", what)
		}
	}
	t.Setenv("GOFLAGS", "-tags=active,other")
	changed("tags without a file change")
	t.Setenv("GOFLAGS", "-tags=active")
	t.Setenv("GOARCH", "amd64")
	changed("architecture")
	t.Setenv("GOARCH", "386")
	write(t, dir, "decision.go", strings.Replace(src, "1", "2", 1))
	changed("same-size source")
	write(t, dir, "decision.go", src)
	const mod = "module example.org/gate\n\ngo 1.22\n"
	write(t, dir, "go.mod", mod+"\nreplace example.org/lib => ./local\n")
	changed("module replacements")
	write(t, dir, "go.mod", mod)
	write(t, dir, "late.go", "package gate\nconst version = 2\n")
	changed("selected sibling")
}

func TestNativeReferenceRejectsUnsafeDecisions(t *testing.T) {
	dir := nativeModule(t)
	write(t, dir, "gate.go", `package gate
var state bool
func impure(x bool) bool { return touch(x) }
func touch(x bool) bool { state = x; return state }
func recursive(x bool) bool { return recursive(!x) }
func wrong(x, y bool) bool { return x || y }
func generic[T ~bool](x T) T { return x }
func bodyless(bool) bool
type hidden struct { ok bool; ptr *int }
func projected(x hidden) bool { return x.ok }
type inner struct { ok bool }
type outer struct { value inner }
func nested(x outer) bool { return x.value.ok }
type embedded struct { inner }
func promoted(x embedded) bool { return x.ok }
func anonymous(x struct{ ok bool }) bool { return x.ok }
func floating(x bool) float64 { return 0 }
type spin uint32
func (*spin) Lock() {}
func (*spin) Unlock() {}
func locked(x spin) bool { return x == 0 }
type label string
func (*label) MarshalText() ([]byte, error) { return nil, nil }
type tagged struct { payload label }
func custom(x bool) tagged { return tagged{} }
func valid(x bool) bool { return x }
`)
	write(t, dir, "candidate.go", `// Code generated by go4t. DO NOT EDIT.
package gate
func generated(x bool) bool { return x }
`)
	var session extract.Session
	for name, reason := range map[string]string{
		"impure": "nonlocal variable state", "recursive": "recursive call", "wrong": "one value argument",
		"generic": "non-generic", "bodyless": "Go body", "projected": "hidden.ptr", "nested": "outer.value",
		"promoted": "embedded", "anonymous": "flat named local struct", "floating": "float64",
		"custom": "MarshalText", "generated": "generated function", "locked": "lock type",
	} {
		if ref, err := session.NativeReference(dir, name); ref != nil || err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("%s: got %v, %v; want rejection containing %q", name, ref, err, reason)
		}
	}
	write(t, dir, "setup.go", "package gate\nfunc init() { state = true }\n")
	if ref, err := new(extract.Session).NativeReference(dir, "valid"); ref != nil || err == nil || !strings.Contains(err.Error(), "init") {
		t.Fatalf("explicit init: got %v, %v", ref, err)
	}
}
