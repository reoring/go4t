package extract_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/extract"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

func write(t *testing.T, dir, name, text string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Check concrete outcomes via the real parser, checker and normalizer, without
// depending on temporary names or the spelling of the generated control flow.
func check(t *testing.T, path, name, assertions string) {
	t.Helper()
	src, err := extract.Function(path, name)
	if err != nil {
		t.Fatal(err)
	}
	file, err := parser.Parse(string(src) + assertions)
	if err != nil {
		t.Fatalf("%v\n%s", err, src)
	}
	file.Name = "candidate.gt"
	mods, err := modules.LoadFiles([]*ast.File{file}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := types.Check(mods)
	if err != nil {
		t.Fatalf("%v\n%s", err, src)
	}
	if diagnostics := laws.CheckProgram(p); len(diagnostics) > 0 {
		t.Fatalf("%v\n%s", diagnostics, src)
	}
}

func TestExtractSelectedFileAndHelpers(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "go.mod", "module example.org/decision\n\ngo 1.22\n")
	write(t, dir, "model.go", `package decision
	type Input struct { Type string; Ready bool }
	type Action struct { Allow bool; Reason string }
	func allowed(x Input) bool { return ready(x) && x.Type != "blocked" }
	func ready(x Input) bool { return x.Ready }
	func unrelated() { panic("not reached") }
	`)
	write(t, dir, "other_test.go", "package decision\nfunc broken() { missing() }\n")
	excluded := write(t, dir, "excluded.go", "//go:build !candidate\n\npackage decision\nfunc decide() {}\n")
	file := write(t, dir, "decision.go", `//go:build candidate

package decision
func decide(match Input) Action {
	if !allowed(match) { return Action{Reason: "${blocked}"} }
	return Action{Allow: true}
}`)
	t.Setenv("GOFLAGS", "-tags=candidate")
	check(t, file, "decide", `
law allowedInput() { decide(Input("open", true)) == Action(true, "") }
law rejectedInput() { decide(Input("blocked", true)) == Action(false, "$${blocked}") }
law notReady() { decide(Input("open", false)).allow == false }
`)
	if out, err := extract.Function(excluded, "decide"); err == nil || out != nil || !strings.Contains(err.Error(), "not selected") {
		t.Fatalf("excluded source: %s, %v", out, err)
	}
}

func TestShadowingAndSwitch(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "gate.go", `package gate
func Check(x int64) int64 { return x + 1 }
func canOpen(check int64, n int64) int64 {
	if n := Check(n); n < 0 { return n }
	check, n = n, check
	switch key := Check(n); key {
	default: check -= 7
	case 1, 2: check += 5
	case 3: return n
	}
	if n > 0 {
		n := check + 1
		check = n * 2
	}
	return check + n
}`)
	check(t, dir, "canOpen", `
law first() { canOpen(0, 10) == 15 }
law second() { canOpen(1, 10) == 33 }
law early() { canOpen(2, 10) == 2 }
law other() { canOpen(3, 10) == 11 }
law shadow() { canOpen(4, -3) == -2 }
`)
}

func TestZeroAndTaglessSwitch(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "score.go", `package score
func Score(x int64) (score int64) {
	switch {
	case x < 0: score = -9223372036854775808
	case x > 0: score++
	}
	return
}`)
	check(t, dir, "Score", `
law negative() { score(-1) == -9223372036854775808 }
law zero() { score(0) == 0 }
law positive() { score(1) == 1 }
`)
}

func TestUnsupportedReachableOperations(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "go.mod", "module example.org/unsafeops\n\ngo 1.22\n")
	write(t, dir, "ops.go", `package ops
var state int64
func mutate(x *int64) int64 { *x = 3; return *x }
func global() int64 { state++; return state }
func effect() bool { println("side effect"); return true }
func direct() bool { return effect() }
func spawn() bool { go effect(); return true }
func receive(ch chan int64) int64 { return <-ch }
func cycle() bool { return again() }
func again() bool { return cycle() }
func machine(x int) int { return x }
func bits(x int64) int64 { return x << 1 }
func loop() bool { for {} }
`)
	for name, reason := range map[string]string{
		"mutate": "*int64", "global": "nonlocal", "direct": "println", "spawn": "GoStmt",
		"receive": "chan int64", "cycle": "recursive", "machine": "type int", "bits": "<<", "loop": "ForStmt",
	} {
		t.Run(name, func(t *testing.T) { reject(t, dir, name, "ops.go:", reason) })
	}
}

func TestExternalCall(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "external.go", `package gate
import "strings"
func normalize(s string) string { return strings.TrimSpace(s) }
`)
	reject(t, dir, "normalize", "external.go:", "strings.TrimSpace")
}

func reject(t *testing.T, dir, name, file, reason string) {
	t.Helper()
	out, err := extract.Function(dir, name)
	if out != nil || err == nil || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), file) || !strings.Contains(err.Error(), reason) {
		t.Fatalf("extract %s: got %s, %v; want rejection with %q at %s", name, out, err, reason, file)
	}
}
