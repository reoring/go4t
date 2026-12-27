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
	checkCandidate(t, src, assertions)
}

func checkCandidate(t *testing.T, src []byte, assertions string) *ast.File {
	t.Helper()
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
	return file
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
func bits(x int64) int64 { return x << 1 }
func loop() bool { for {} }
`)
	pkg, err := extract.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for name, reason := range map[string]string{
		"mutate": "*int64", "global": "nonlocal", "direct": "println", "spawn": "GoStmt",
		"receive": "chan int64", "cycle": "recursive", "bits": "<<", "loop": "ForStmt",
	} {
		t.Run(name, func(t *testing.T) { rejectLoaded(t, pkg, name, "ops.go:", reason) })
	}
}

func TestMachineIntUsesSelectedTarget(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "machine.go", `package gate
type count int
func machine(x count) int { return int(x) + 1 }
func wide(x int64) int64 { return x + 1 }
`)
	t.Setenv("GOOS", "linux")
	t.Setenv("GOARCH", "amd64")
	check(t, dir, "machine", `
law overflow() { machine(9223372036854775807) == -9223372036854775808 }
`)
	t.Setenv("GOARCH", "386")
	pkg, err := extract.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	rejectLoaded(t, pkg, "machine", "machine.go:", "target int is 32 bits")
	src, err := pkg.Function("wide")
	if err != nil {
		t.Fatal(err)
	}
	checkCandidate(t, src, `
law unaffected() { wide(2147483647) == 2147483648 }
`)
}

func TestExternalConstantsAndStrings(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "go.mod", "module example.org/gate\n\ngo 1.22\n")
	if err := os.Mkdir(filepath.Join(dir, "policy"), 0700); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "policy/limits.go", `package strings
type label string
const Name label = "Σ"
const Limit int64 = 1 << 35
const Magnitude = 1 << 63
func EqualFold(a, b string) bool { return false }
`)
	write(t, dir, "external.go", `package gate
import (
	"strings"
	p "example.org/gate/policy"
)
func matches(string string, n int64) bool {
	return n != -p.Magnitude && n < p.Limit && strings.EqualFold(strings.TrimSpace(string), stringName())
}
func stringName() string { return string(p.Name) }
func unknown(s string) string { return strings.ToUpper(s) }
func lookalike(s string) bool { return p.EqualFold(s, "x") }
`)
	pkg, err := extract.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for name, reason := range map[string]string{"unknown": "strings.ToUpper", "lookalike": "p.EqualFold"} {
		rejectLoaded(t, pkg, name, "external.go:", reason)
	}
	src, err := pkg.Function("matches")
	if err != nil {
		t.Fatal(err)
	}
	checkCandidate(t, src, `
law finalSigma() { matches("　ς ", 34359738367) == true }
law tooMany() { matches("σ", 34359738368) == false }
law excluded() { matches("σ", -9223372036854775808) == false }
law different() { matches("s", 1) == false }
`)
}

func TestTimeObservations(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "window.go", `package gate
import tm "time"
type stamp = tm.Time
type window struct{ last stamp }
func active(w window, now tm.Time, span tm.Duration) bool {
	return !w.last.IsZero() && tm.Time.Before(now, w.last.Add(span + tm.Second))
}
func same(a, b window) bool { return a == b }
func raw(t tm.Time) int64 { return t.UnixNano() }
func clock() tm.Time { return tm.Now() }
func zero() tm.Time { return tm.Time{} }
func is(t, u tm.Time) bool { switch t { case u: return true }; return false }
`)
	pkg, err := extract.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	src, err := pkg.Function("active")
	if err != nil {
		t.Fatal(err)
	}
	checkCandidate(t, src, `
law exact(t timepoint.Instant, now timepoint.Instant, span Int) {
  active(Window(t), now, span) ==
    (!timepoint.isZero(t) && timepoint.before(now, timepoint.add(t, span + 1000000000)))
}
`)
	for name, reason := range map[string]string{
		"same": "unsupported equality", "is": "unsupported equality", "raw": "t.UnixNano",
		"clock": "tm.Now", "zero": "construction of time.Time",
	} {
		rejectLoaded(t, pkg, name, "window.go:", reason)
	}
}

func TestExplicitProjectionOnlyOnInputs(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "model.go", `package gate
type input struct { name string; extra *int64; ready bool }
type request struct { input }
func allowed(r request) bool { return ready(r.input) && r.name == "ok" }
func ready(i input) bool { return i.ready }
func observe(r request) bool { return r.extra == nil }
func same(a, b request) bool { return a == b }
func echo(r request) request { return r }
func makeInput() bool { return ready(input{ready: true}) }
`)
	pkg, err := extract.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	src, err := pkg.Function("allowed")
	if err != nil {
		t.Fatal(err)
	}
	file := checkCandidate(t, src, `
law positive() { allowed(Request(Input("ok", true))) == true }
law negative() { allowed(Request(Input("ok", false))) == false }
`)
	if len(file.Comments) != 1 || !strings.Contains(file.Comments[0].Text, "input.extra") {
		t.Fatalf("missing projection notice: %s", src)
	}
	for name, reason := range map[string]string{
		"observe": "extra", "same": "unsupported equality",
		"echo": "result of projected", "makeInput": "construction of projected",
	} {
		rejectLoaded(t, pkg, name, "model.go:", reason)
	}
}

func TestFunctionsSharePrivateDependencies(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "roots.go", `package gate
type input struct{ allow bool }
func accepted(x input) bool { return internal(x) }
func denied(x input) bool { return !internal(x) }
func internal(x input) bool { return x.allow }
func effect() bool { println("bad"); return true }
`)
	src, err := extract.Functions(dir, []string{"accepted", "denied", "accepted"})
	if err != nil {
		t.Fatal(err)
	}
	checkCandidate(t, src, `
law first() { accepted(Input(true)) == true }
law second() { denied(Input(true)) == false }
`)
	for _, names := range [][]string{nil, {"accepted", "missing"}, {"accepted", "effect"}} {
		out, err := extract.Functions(dir, names)
		if err == nil || out != nil {
			t.Fatalf("partial extraction for %v: %s, %v", names, out, err)
		}
		if len(names) > 0 && !strings.Contains(err.Error(), names[1]) {
			t.Fatalf("missing failing root in %v", err)
		}
	}
}

func rejectLoaded(t *testing.T, pkg *extract.Package, name, file, reason string) {
	t.Helper()
	out, err := pkg.Function(name)
	if out != nil || err == nil || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), file) || !strings.Contains(err.Error(), reason) {
		t.Fatalf("extract %s: got %s, %v; want rejection with %q at %s", name, out, err, reason, file)
	}
}
