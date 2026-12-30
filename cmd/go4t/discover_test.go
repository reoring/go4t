package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	v "github.com/reoring/go4t/verify/discovery"
)

const discoverTestRequests = `package requests
type State = {issued: Int, pending: Int, completed: Int, cancelled: Int}
type Event = Issue | Complete | Cancel | Retry
func initial() State { State(0, 0, 0, 0) }
func step(s State, e Event) State {
  match e {
    Issue => s{issued: s.issued + 1, pending: s.pending + 1}
    Complete => s{pending: s.pending - 1, completed: s.completed + 1}
    Cancel => s{pending: s.pending - 1, cancelled: s.cancelled + 1}
    Retry => s
  }
}
`

func discoverTestBroken() string {
	return strings.Replace(discoverTestRequests, "Retry => s", "Retry => s{completed: s.completed + 1}", 1)
}

type discoverTestWitness struct {
	Events        []string
	Before, After int64
}

type discoverTestReport struct {
	Verdict     string
	Laws        []v.Law
	Selection   v.Selection
	Comparisons []struct {
		Status  string
		Witness *discoverTestWitness
	}
	Repairs []struct {
		Event, Field string
		Adjustment   int64
	}
	Exceptions []struct {
		Law   v.Law
		Event int
		Delta int64
	}
}

func discoverTestCLI(t *testing.T, dir, want string, args ...string) discoverTestReport {
	t.Helper()
	out, diag, code := toolsCommand(t, dir, "", append([]string{"discover", "model.gt"}, args...)...)
	var r discoverTestReport
	success := want == "DISCOVERED" || want == "NO_LAWS_FOUND" || want == "PROVED" || want == "PRESERVED"
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Verdict != want || (code == 0) != success || strings.Contains(diag, "panic:") {
		t.Fatalf("discover %v: want %s, exit=%d, JSON error=%v\n%s\n%s", args, want, code, err, out, diag)
	}
	return r
}

func discoverTestReject(t *testing.T, dir string, args ...string) {
	t.Helper()
	out, diag, code := toolsCommand(t, dir, "", append([]string{"discover", "model.gt"}, args...)...)
	var r discoverTestReport
	if code == 0 || strings.Contains(diag, "panic:") || (out != "" && (json.Unmarshal([]byte(out), &r) != nil || r.Verdict == "LOST" || r.Verdict == "PROVED" || r.Verdict == "PRESERVED")) {
		t.Fatalf("invalid input accepted, crashed or classified as a regression: %v: %s %s", args, out, diag)
	}
}

func discoverTestOrdinary(t *testing.T, dir string) {
	t.Helper()
	if out, diag, code := toolsCommand(t, dir, "", "check", "proof"); code != 0 {
		t.Fatalf("ordinary check failed: %s %s", out, diag)
	}
}

func discoverTestAdopt(t *testing.T, dir string, s v.Selection) {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	toolsWrite(t, filepath.Join(dir, "adopt.json"), string(b))
}

// Compare the sparse observation to an independently specified dense one,
// allowing a simultaneous sign change of both sides (never division by two).
func discoverTestEquation(l v.Law, kind string, level int64, coefficients ...int64) bool {
	if l.Kind != kind || len(l.Terms) == 0 {
		return false
	}
	sign := int64(1)
	if l.Terms[0].Coefficient < 0 {
		sign = -1
	}
	n := 0
	for i, c := range coefficients {
		if c == 0 {
			continue
		}
		if n >= len(l.Terms) || l.Terms[n].Field != i || l.Terms[n].Coefficient != sign*c {
			return false
		}
		n++
	}
	return n == len(l.Terms) && l.Level == sign*level
}

func (r discoverTestReport) loss(t *testing.T, events ...string) *discoverTestWitness {
	t.Helper()
	for _, c := range r.Comparisons {
		if w := c.Witness; c.Status == "LOST" && w != nil && w.Events != nil && slices.Equal(w.Events, events) {
			return w
		}
	}
	t.Fatalf("missing replayed loss at %v: %+v", events, r.Comparisons)
	return nil
}

func TestDiscoverRequests(t *testing.T) {
	dir := toolsModule(t)
	file := toolsWrite(t, filepath.Join(dir, "model.gt"), discoverTestRequests)
	old := discoverTestCLI(t, dir, "DISCOVERED", "--family", "conservation", "--emit-proof", "proof", "--emit-discovery", "search")
	if len(old.Laws) != 1 || !discoverTestEquation(old.Laws[0], v.Conservation, 0, 1, -1, -1, -1) || !reflect.DeepEqual(old.Selection.Laws, old.Laws) {
		t.Fatalf("expected issued = pending + completed + cancelled: %+v", old)
	}
	if files, err := filepath.Glob(filepath.Join(dir, "search", "*.json")); err != nil || len(files) == 0 {
		t.Fatalf("missing separate search diagnostics: %v", err)
	}
	discoverTestOrdinary(t, dir)
	discoverTestCLI(t, dir, "PROVED", "--check", "proof")
	discoverTestCLI(t, dir, "PRESERVED", "--family", "conservation", "--baseline", "proof")
	discoverTestAdopt(t, dir, old.Selection)
	discoverTestCLI(t, dir, "PROVED", "--require", "adopt.json")

	broken := discoverTestBroken()
	toolsWrite(t, file, broken)
	discoverTestReject(t, dir, "--check", "proof")
	if r := discoverTestCLI(t, dir, "NO_LAWS_FOUND", "--family", "conservation"); len(r.Laws) != 0 {
		t.Fatalf("published unproved conservation: %+v", r.Laws)
	}
	lost := discoverTestCLI(t, dir, "LOST", "--family", "conservation", "--baseline", "proof", "--suggest-repairs")
	if w := lost.loss(t, "Retry"); w.Before != 0 || w.After != -old.Laws[0].Terms[0].Coefficient {
		t.Fatalf("wrong signed drift: %+v", w)
	}
	want := map[string]int64{"issued": 1, "pending": -1, "completed": -1, "cancelled": -1}
	for _, edit := range lost.Repairs {
		if delta, ok := want[edit.Field]; !ok || edit.Event != "Retry" || edit.Adjustment != delta {
			t.Fatalf("unexpected or duplicate suggestion: %+v", edit)
		}
		delete(want, edit.Field)
	}
	if len(want) != 0 {
		t.Fatalf("missing alternative repairs: %v", want)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != broken {
		t.Fatalf("suggestions must not change the input: %v", err)
	}
	discoverTestCLI(t, dir, "LOST", "--require", "adopt.json").loss(t, "Retry")

	// Same transition equations, different initial level: the old claim
	// is lost at the empty prefix, not refitted to the new start.
	toolsWrite(t, file, strings.Replace(discoverTestRequests, "State(0,", "State(1,", 1))
	discoverTestCLI(t, dir, "LOST", "--require", "adopt.json").loss(t)
	old.Selection.Laws = []v.Law{}
	discoverTestAdopt(t, dir, old.Selection)
	discoverTestReject(t, dir, "--require", "adopt.json")
}

func TestDiscoverEvidence(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), discoverTestRequests)
	discoverTestCLI(t, dir, "DISCOVERED", "--family", "conservation", "--emit-proof", "proof")
	files, err := filepath.Glob(filepath.Join(dir, "proof", "*.proof.gt"))
	if err != nil || len(files) != 1 {
		t.Fatalf("expected one proof file, got %v: %v", files, err)
	}
	proof, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "proof", "evidence.json")
	evidence, err := os.ReadFile(path)
	if err != nil || !json.Valid(evidence) {
		t.Fatalf("missing or malformed evidence: %v", err)
	}
	t.Setenv("PATH", t.TempDir())
	discoverTestCLI(t, dir, "PROVED", "--check", "proof")
	toolsWrite(t, path, "{}")
	discoverTestReject(t, dir, "--check", "proof")
	// A true but irrelevant theorem passes ordinary check. Refresh even
	// the supplied digest; it is not a substitute for checking the claim.
	weak := "package requests\nlaw unrelated() { true } proof { refl }\n"
	toolsWrite(t, files[0], weak)
	toolsWrite(t, path, strings.ReplaceAll(string(evidence), abstractSHA(proof), abstractSHA([]byte(weak))))
	discoverTestOrdinary(t, dir)
	discoverTestReject(t, dir, "--check", "proof")
}

func TestDiscoverAllowed(t *testing.T) {
	dir := toolsModule(t)
	model := discoverTestBroken() + `func permitted(s State, e Event) Bool {
  match e {
    Retry => false
    _ => true
  }
}
`
	toolsWrite(t, filepath.Join(dir, "model.gt"), model)
	r := discoverTestCLI(t, dir, "DISCOVERED", "--family", "conservation", "--allowed", "permitted", "--emit-proof", "proof")
	if len(r.Laws) != 1 || !discoverTestEquation(r.Laws[0], v.Conservation, 0, 1, -1, -1, -1) {
		t.Fatalf("disabled Retry still affected the equation: %+v", r.Laws)
	}
	discoverTestCLI(t, dir, "PROVED", "--allowed", "permitted", "--check", "proof")
	discoverTestReject(t, dir, "--check", "proof")
	discoverTestAdopt(t, dir, r.Selection)
	discoverTestCLI(t, dir, "INCOMPARABLE", "--require", "adopt.json")
}

func TestDiscoverBalanceAndCutoff(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), discoverTestBroken())
	discoverTestCLI(t, dir, "BOUNDED", "--family", "balance", "--candidate-limit", "1", "--emit-proof", "partial")
	if _, err := os.Stat(filepath.Join(dir, "partial")); !os.IsNotExist(err) {
		t.Fatal("published an incomplete proof")
	}
	r := discoverTestCLI(t, dir, "DISCOVERED", "--family", "balance", "--coefficient-bound", "1", "--find-exceptions")
	if !slices.ContainsFunc(r.Laws, func(l v.Law) bool {
		return discoverTestEquation(l, v.Balance, 0, 1, -1, -1, -1) && slices.Equal(l.Flow, []int64{0, 0, 0, -l.Terms[0].Coefficient})
	}) {
		t.Fatalf("missing signed Retry flow: %+v", r.Laws)
	}
	var retry, complete bool
	for _, h := range r.Exceptions {
		retry = retry || h.Event == 3 && h.Delta == -1
		complete = complete || h.Event == 1 && h.Delta == 1
	}
	if !retry || !complete {
		t.Fatalf("expected competing explanations, got %+v", r.Exceptions)
	}
}

func TestDiscoverNoisyWrappingLevel(t *testing.T) {
	dir := toolsModule(t)
	var fields, values strings.Builder
	for i := range 100 {
		fmt.Fprintf(&fields, "bit%d: Bool, ", i)
		values.WriteString("false, ")
	}
	model := fmt.Sprintf(`package noisy
type State = {%sa: Int, b: Int}
type Event = Slide | Wait
func initial() State { State(%s9223372036854775807, 1) }
func step(s State, e Event) State {
  match e {
    Slide => s{a: s.a + 1, b: s.b - 1}
    Wait => s
  }
}
`, fields.String(), values.String())
	toolsWrite(t, filepath.Join(dir, "model.gt"), model)
	r := discoverTestCLI(t, dir, "DISCOVERED", "--family", "conservation")
	want := append(make([]int64, 100), 1, 1)
	if len(r.Laws) != 1 || !discoverTestEquation(r.Laws[0], v.Conservation, math.MinInt64, want...) {
		t.Fatalf("lost full-record indices or wrapped level: %+v", r.Laws)
	}
}

func TestDiscoverGuardRecovery(t *testing.T) {
	dir := toolsModule(t)
	model := `package pool
type Phase = Cold | Online | Repair | Unreachable deriving Eq
type State = {phase: Phase, free: Int, busy: Int}
type Event = Open | Fault | Resume | Move | Drift
func initial() State { State(Cold, 0, 0) }
func step(s State, e Event) State {
  match e {
    Open => State(Online, 7, 0)
    Fault => if s.phase == Online { State(Repair, 0, 0) } else { s }
    Resume => if s.phase == Repair { State(Online, 6, 1) } else { s }
    Move => s{free: s.free - 1, busy: s.busy + 1}
    Drift => if s.phase == Online { s } else { s{free: s.free + 1} }
  }
}
`
	file := toolsWrite(t, filepath.Join(dir, "model.gt"), model)
	r := discoverTestCLI(t, dir, "DISCOVERED", "--family", "guarded", "--coefficient-bound", "1", "--emit-proof", "proof")
	if len(r.Laws) != 1 || !discoverTestEquation(r.Laws[0], v.Guarded, 7, 0, 1, 1) || !slices.Equal(r.Laws[0].Guard, []v.Literal{{Field: 0, Value: 1}}) {
		t.Fatalf("expected only Online => free + busy == 7: %+v", r.Laws)
	}
	discoverTestOrdinary(t, dir)
	discoverTestAdopt(t, dir, r.Selection)
	toolsWrite(t, file, strings.Replace(model, "Online, 6, 1", "Online, 5, 1", 1))
	discoverTestCLI(t, dir, "BOUNDED", "--require", "adopt.json", "--replay-steps", "1")
	discoverTestCLI(t, dir, "LOST", "--require", "adopt.json").loss(t, "Open", "Fault", "Resume")
	toolsWrite(t, file, strings.Replace(model, "s.busy + 1", "s.busy + 2", 1))
	discoverTestCLI(t, dir, "LOST", "--require", "adopt.json").loss(t, "Open", "Move")
}

func TestDiscoverAffine(t *testing.T) {
	dir := toolsModule(t)
	model := `package offsets
type State = {slot: Int, stamp: Int}
type Event = Shift | Clear
func initial() State { State(0, 7) }
func step(s State, e Event) State {
  match e {
    Shift => State(s.slot + 1, 2 * s.slot + 9)
    Clear => State(0, 7)
  }
}
`
	file := toolsWrite(t, filepath.Join(dir, "model.gt"), model)
	r := discoverTestCLI(t, dir, "DISCOVERED", "--family", "affine", "--coefficient-bound", "2")
	if len(r.Laws) != 1 || !discoverTestEquation(r.Laws[0], v.Affine, -7, 2, -1) {
		t.Fatalf("expected 2 * slot - stamp == -7: %+v", r.Laws)
	}
	// The slope mutation is invisible on every one-step sample from zero.
	discoverTestAdopt(t, dir, r.Selection)
	toolsWrite(t, file, strings.Replace(model, "2 * s.slot", "3 * s.slot", 1))
	discoverTestCLI(t, dir, "LOST", "--require", "adopt.json").loss(t, "Shift", "Shift")
}

func TestDiscoverModular(t *testing.T) {
	dir := toolsModule(t)
	model := `package parity
type State = {ticks: Int}
type Event = Advance | Idle
func initial() State { State(9223372036854775807) }
func step(s State, e Event) State {
  match e {
    Advance => s{ticks: s.ticks + 2}
    Idle => s
  }
}
`
	file := toolsWrite(t, filepath.Join(dir, "model.gt"), model)
	r := discoverTestCLI(t, dir, "DISCOVERED", "--family", "modular")
	if len(r.Laws) != 1 || !discoverTestEquation(r.Laws[0], v.Modular, math.MinInt64, math.MinInt64) {
		t.Fatalf("parity must not be cancelled to a constant ticks claim: %+v", r.Laws)
	}
	toolsWrite(t, file, strings.Replace(model, "s.ticks + 2", "s.ticks + 3", 1))
	discoverTestCLI(t, dir, "NO_LAWS_FOUND", "--family", "modular")
}
