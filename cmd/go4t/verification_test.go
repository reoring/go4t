package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/verify"
)

func verificationCommand(t *testing.T, dir string, want verify.Verdict, args ...string) verify.Report {
	t.Helper()
	out, stderr, code := toolsCommand(t, dir, "", args...)
	var r verify.Report
	success := want == verify.Exhaustive || want == verify.Proved
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Verdict != want || (code == 0) != success {
		t.Fatalf("%q: expected %s, exit %d: %s\n%s", args, want, code, out, stderr)
	}
	return r
}

func TestVerificationExtractAndCompare(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "old.go"), `package old
type Facts struct { SQLGranted, WALReady, WorkerSame bool }
func canOpen(f Facts) bool {
 if !f.SQLGranted { return false }; if !f.WALReady { return false }; return f.WorkerSame
}
func choice(x int64, s string) bool {
 v := x < 0
 switch s { case "deny": v = false; case "override": v = true }
 return v
}
func impure(p *bool) bool { *p = true; return *p }
`)
	for _, tc := range []struct {
		name  string
		count uint64
		flags []string
	}{
		{"canOpen", 8, nil}, {"choice", 9, []string{"--ints", "-1:1", "--string", "deny", "--string", "override", "--string", ""}},
	} {
		file := tc.name + ".gt"
		if out, stderr, code := toolsCommand(t, dir, "", "extract", ".", "--func", tc.name, "-o", file); code != 0 {
			t.Fatalf("extract: %s %s", out, stderr)
		}
		args := append([]string{"verify", file, "--against", ".", "--func", tc.name}, tc.flags...)
		if r := verificationCommand(t, dir, verify.Exhaustive, args...); r.Checked != tc.count {
			t.Fatalf("domain: %+v", r)
		}
	}
	verificationCommand(t, dir, verify.Unsupported, "verify", "--against", ".", "--func", "choice", "choice.gt")
	if _, stderr, code := toolsCommand(t, dir, "", "extract", "--func", "impure", "."); code == 0 || !strings.Contains(stderr, "UNSUPPORTED") {
		t.Fatalf("pointer mutation: %d %s", code, stderr)
	}
	// Dropping a checkpoint must be caught independently of extraction.
	toolsWrite(t, filepath.Join(dir, "broken.gt"), `package wake
type Facts = Facts{sQLGranted: Bool, wALReady: Bool, workerSame: Bool}
func open(f Facts) Bool { f.sQLGranted && f.workerSame }
`)
	r := verificationCommand(t, dir, verify.Counterexample, "verify", "--against", "old.go", "--func", "canOpen", "--candidate", "open", "broken.gt")
	if r.Want != false || r.Got != true || len(r.Inputs) != 1 {
		t.Fatalf("wrong witness: %+v", r)
	}
}

func TestVerificationFiniteMirrors(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "old.go"), `package old
type Entry int
type Choice interface { tag() }
type ChoiceNoneHere struct{}
type ChoiceValueHere struct{ F0 bool }
func (ChoiceNoneHere) tag() {}
func (ChoiceValueHere) tag() {}
func decide(e Entry, c Choice) bool { v, ok := c.(ChoiceValueHere); return e == 1 && ok && v.F0 }
`)
	toolsWrite(t, filepath.Join(dir, "new.gt"), `package candidate
type Entry = Idle | Running | Stopped deriving Eq
type Choice = NoneHere | ValueHere(Bool)
func decide(e Entry, c Choice) Bool {
 match c { NoneHere => false | ValueHere(b) => e == Running && b }
}
`)
	if r := verificationCommand(t, dir, verify.Exhaustive, "verify", "--against", ".", "new.gt"); r.Checked != 9 {
		t.Fatalf("missing constructors: %+v", r)
	}
	if r := verificationCommand(t, dir, verify.Bounded, "verify", "--limit", "8", "--against", ".", "new.gt"); r.Checked != 8 {
		t.Fatalf("ignored limit: %+v", r)
	}
}

func TestVerificationExportCollision(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "old.go"), "package old\nfunc decide(b bool) bool { return b }\n")
	toolsWrite(t, filepath.Join(dir, "new.gt"), `package gate
type Decide = Decide{allowed: Bool}
func observe(d Decide) Bool { d.allowed }
func decide(b Bool) Bool { b }
`)
	// Both the original spelling and the explicit Go ABI spelling must
	// select the wrapper, never the identically named Go type.
	for _, name := range []string{"decide", "DecideFn"} {
		r := verificationCommand(t, dir, verify.Exhaustive, "verify", "--against", ".", "--candidate", name, "new.gt")
		if r.Checked != 2 {
			t.Fatalf("incomplete domain for %s: %+v", name, r)
		}
	}
}

func TestVerificationSMT(t *testing.T) {
	if _, err := exec.LookPath("z3"); err != nil {
		t.Skip("z3 not installed")
	}
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "old.go"), `package old
func decide(x int64, granted bool) bool { if !granted { return false }; return x+1 > x }
`)
	file := filepath.Join(dir, "new.gt")
	args := []string{"verify", "--engine", "smt", "--against", ".", file}
	toolsWrite(t, file, "package gate\nfunc decide(x Int, granted Bool) Bool { granted && x + 1 > x }\n")
	verificationCommand(t, dir, verify.Proved, args...)
	toolsWrite(t, file, "package gate\nfunc decide(x Int, granted Bool) Bool { granted }\n")
	out, stderr, status := toolsCommand(t, dir, "", args...)
	if status != 1 || !strings.Contains(out, `"inputs":[9223372036854775807,true]`) || !strings.Contains(out, `"want":false,"got":true`) || !strings.Contains(out, `"COUNTEREXAMPLE"`) {
		t.Fatalf("wanted replayed overflow witness, got %d %s %s", status, out, stderr)
	}
}

func TestVerificationExploreAndReplay(t *testing.T) {
	dir := toolsModule(t)
	file := filepath.Join(dir, "step.gt")
	src := `package machine
type Event = Start | Lose | Retry
type State = Idle | Waiting | Lost | Unsafe deriving Eq
func initial() State { Idle }
func step(s State, e Event) State {
 match e {
  Start => Waiting
  Lose => if s == Waiting { Lost } else { s }
  Retry => if s == Lost { Unsafe } else { s }
 }
}
func safe(s State) Bool { s != Unsafe }
`
	toolsWrite(t, file, src)
	verificationCommand(t, dir, verify.Bounded, "explore", file, "--depth", "2")
	r := verificationCommand(t, dir, verify.Counterexample, "explore", file, "--invariant", "safe", "--save-test", "trace_test.go")
	if !slices.Equal(r.Events, []string{"Start", "Lose", "Retry"}) {
		t.Fatalf("wrong witness: %+v", r)
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	toolsWrite(t, filepath.Join(dir, "trace.json"), string(data))
	verificationCommand(t, dir, verify.Counterexample, "explore", "--replay", "trace.json", file)
	regression := func(wantPass bool) {
		t.Helper()
		if _, stderr, status := toolsCommand(t, dir, "", "build", "--emit-go", ".", "--package", "candidate", file); status != 0 {
			t.Fatal(stderr)
		}
		cmd := exec.Command("go", "test", "-run", "^TestInvariantTrace$", ".")
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if (err == nil) != wantPass || (!wantPass && !strings.Contains(string(out), "event 3 (Retry)")) {
			t.Fatalf("regression: %v %s", err, out)
		}
	}
	regression(false)
	toolsWrite(t, file, strings.Replace(src, "{ Unsafe }", "{ Waiting }", 1))
	regression(true)
	verificationCommand(t, dir, verify.Tested, "explore", file, "--replay", "trace.json")
	verificationCommand(t, dir, verify.Exhaustive, "explore", file)
	if _, err := os.Stat(filepath.Join(dir, "go4t_reference.go")); !os.IsNotExist(err) {
		t.Fatal("original package changed")
	}
}
