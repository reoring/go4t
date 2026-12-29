package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/population"
	"github.com/reoring/go4t/verify"
	engine "github.com/reoring/go4t/verify/population"
)

func populationFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "populations", name+".gt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func populationCommand(t *testing.T, dir string, want verify.Verdict, args ...string) (population.Report, string) {
	t.Helper()
	out, diag, code := toolsCommand(t, dir, "", args...)
	var r population.Report
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Verdict != want || (code == 0) != want.Success() {
		t.Fatalf("%v: expected %s, got exit %d: %v %s\n%s", args, want, code, err, diag, out)
	}
	if (r.Trace != nil) != (want == verify.Counterexample) {
		t.Fatalf("wrong trace scope: %s", out)
	}
	if want != verify.Proved && (r.Scope.Population == "all_finite" || r.Proof != nil || r.ProofFile != "" || len(r.Artifacts) != 0) {
		t.Fatalf("proof advertised without certificate: %s", out)
	}
	return r, out
}

func TestPopulationLifting(t *testing.T) {
	for _, tc := range []struct {
		model, name string
		flags       []string
	}{
		{"writers", "Writers", []string{"--strengthen", "auto"}},
		{"delivery", "Delivery", []string{"--strengthen", "auto"}},
		{"directed", "Directed", nil},
		{"seal", "Sealing", []string{"--strengthen", "auto"}},
		{"writers", "Writers", []string{"--candidate", "busyIfWriter"}},
	} {
		t.Run(tc.model, func(t *testing.T) {
			dir := toolsModule(t)
			model := populationFixture(t, tc.model)
			toolsWrite(t, filepath.Join(dir, "model.gt"), model)
			args := append([]string{"prove", "model.gt", "--population", tc.name, "--emit-proof", "review"}, tc.flags...)
			r, out := populationCommand(t, dir, verify.Proved, args...)
			if r.Scope.Population != "all_finite" || r.Scope.Minimum != 1 || r.Scope.Size != 0 || r.Scope.ExecutionLength != "unbounded" || r.Proof == nil || !slices.Contains(r.Proof.Laws, "_pop9Safety") || r.Diagnostic != nil {
				t.Fatal(out)
			}
			if tc.model == "delivery" && (r.Candidates != 24 || len(r.Selected) != 1 || r.Selected[0].Arity != 1) {
				t.Fatalf("wrong local template scope: %s", out)
			}
			if tc.model == "seal" && !slices.ContainsFunc(r.Selected, func(h engine.Helper) bool { return h.Arity == 2 }) {
				t.Fatalf("missing pair helper: %s", out)
			}
			if tc.model == "writers" && len(r.Selected) == 0 {
				t.Fatalf("missing writer helper: %s", out)
			}
			for file, expected := range map[string]string{"evidence.json": out, "model.gt": model} {
				data, err := os.ReadFile(filepath.Join(dir, "review", file))
				if err != nil || !bytes.Equal(data, []byte(expected)) {
					t.Fatalf("bundle %s: %v", file, err)
				}
			}
			if stdout, stderr, status := toolsCommand(t, dir, "", "check", "review"); status != 0 || strings.Contains(stderr, "not proved") {
				t.Fatalf("independent check: %s%s", stdout, stderr)
			}
			t.Logf("%s: %d laws, %d candidates, retained %v", tc.name, len(r.Proof.Laws), r.Candidates, r.Selected)
		})
	}
}

func TestPopulationSearchAndReplay(t *testing.T) {
	dir := toolsModule(t)
	good := populationFixture(t, "delivery")
	toolsWrite(t, filepath.Join(dir, "model.gt"), good)
	toolsWrite(t, filepath.Join(dir, "bad.gt"), strings.Replace(good, "invalidated: a.pending", "invalidated: false", 1))
	args := []string{"explore", "model.gt", "--population", "Delivery", "--size", "3"}
	r, _ := populationCommand(t, dir, verify.Exhaustive, args...)
	if r.Checked != 216 || r.Scope.Population != "fixed" || r.Scope.Size != 3 || r.Scope.Symmetry {
		t.Fatal(r)
	}
	r, _ = populationCommand(t, dir, verify.Exhaustive, append(args, "--symmetry", "auto")...)
	if r.Checked != 56 || !r.Scope.Symmetry {
		t.Fatal(r)
	}
	populationCommand(t, dir, verify.Bounded, append(args, "--states", "1")...)
	populationCommand(t, dir, verify.Bounded, append(args, "--depth", "0")...)
	args[1] = "bad.gt"
	r, out := populationCommand(t, dir, verify.Counterexample, append(args, "--symmetry", "auto")...)
	want := []engine.Action{{Actor: 0, Event: "Send"}, {Actor: 0, Event: "Fence"}, {Actor: 0, Event: "Arrive"}}
	if !slices.Equal(*r.Trace, want) {
		t.Fatalf("slots not lifted: %s", out)
	}
	file := toolsWrite(t, filepath.Join(dir, "trace.json"), out)
	args = append(args, "--replay", file)
	populationCommand(t, dir, verify.Counterexample, args...)
	args[1] = "model.gt"
	populationCommand(t, dir, verify.Tested, args...)
	for _, broken := range []string{
		strings.Replace(out, `"actor":0,`, "", 1), strings.Replace(out, `"actor":0`, `"actor":3`, 1),
		strings.Replace(out, `"size":3`, `"size":2`, 1), strings.Replace(out, `"event":"Fence"`, `"event":"NotAnEvent"`, 1),
	} {
		toolsWrite(t, file, broken)
		if stdout, _, code := toolsCommand(t, dir, "", args...); code == 0 || stdout != "" {
			t.Fatalf("invalid replay accepted: %s", stdout)
		}
	}
}

func TestPopulationFalseGeneralization(t *testing.T) {
	dir := toolsModule(t)
	for _, tc := range []struct {
		model, name, old, new string
		trace                 []engine.Action
	}{
		{"writers", "Writers", "RetryRelease => (busy, a)", "RetryRelease => match a { Retired => (false, a); _ => (busy, a) }", []engine.Action{{Actor: 0, Event: "Acquire"}, {Actor: 0, Event: "Release"}, {Actor: 1, Event: "Acquire"}, {Actor: 0, Event: "RetryRelease"}, {Actor: 2, Event: "Acquire"}}},
		{"seal", "Sealing", "!a && !g.multiple", "!a", []engine.Action{{Actor: 0, Event: "Activate"}, {Actor: 1, Event: "Activate"}, {Actor: 2, Event: "Seal"}}},
	} {
		bad := strings.Replace(populationFixture(t, tc.model), tc.old, tc.new, 1)
		toolsWrite(t, filepath.Join(dir, "bad.gt"), bad)
		for size := 1; size <= 2; size++ {
			populationCommand(t, dir, verify.Exhaustive, "explore", "bad.gt", "--population", tc.name, "--size", strconv.Itoa(size))
		}
		r, out := populationCommand(t, dir, verify.Counterexample, "prove", "bad.gt", "--population", tc.name, "--strengthen", "auto", "--emit-proof", "badproof")
		if r.Failed != "pair" || r.Scope.Size != 3 || !slices.Equal(*r.Trace, tc.trace) {
			t.Fatal(out)
		}
		if _, err := os.Stat(filepath.Join(dir, "badproof")); !os.IsNotExist(err) {
			t.Fatal("published a failed proof")
		}
	}
	toolsWrite(t, filepath.Join(dir, "writers.gt"), populationFixture(t, "writers"))
	r, out := populationCommand(t, dir, verify.Unknown, "prove", "writers.gt", "--population", "Writers")
	if r.Diagnostic == nil || r.Diagnostic.Verdict != verify.Exhaustive || r.DiagnosticSize != 3 {
		t.Fatal(out)
	}
	populationCommand(t, dir, verify.Bounded, "prove", "writers.gt", "--population", "Writers", "--strengthen", "auto", "--pairs", "1")
}

func TestPopulationEffectsAndInitialState(t *testing.T) {
	const model = `package control
//go4t:population Gate
//go4t:shared Bool
//go4t:participant Bool
//go4t:transition update
//go4t:global closed
//go4t:effect permitted
type Event = Attempt | Wait deriving Debug
func initialShared() Bool { false }
func initialWorker() Bool { false }
func update(g Bool, a Bool, _e Event) (Bool, Bool) { (g, a) }
func closed(g Bool) Bool { !g }
func permitted(g Bool, _a Bool, e Event) Bool {
  match e { Attempt => !g; Wait => true }
}
`
	dir := toolsModule(t)
	file := toolsWrite(t, filepath.Join(dir, "control.gt"), model)
	prove := []string{"prove", "control.gt", "--population", "Gate"}
	populationCommand(t, dir, verify.Proved, prove...)
	// There is only one reachable state. Reject a prohibited transition
	// even though hashing the successor gives exactly the current state.
	toolsWrite(t, file, strings.Replace(model, "Attempt => !g", "Attempt => g", 1))
	for _, args := range [][]string{prove, {"explore", "control.gt", "--population", "Gate", "--size", "1", "--states", "1", "--symmetry", "auto"}} {
		r, out := populationCommand(t, dir, verify.Counterexample, args...)
		if r.Failed != "effect" || !slices.Equal(*r.Trace, []engine.Action{{Actor: 0, Event: "Attempt"}}) {
			t.Fatal(out)
		}
	}
	toolsWrite(t, file, strings.Replace(model, "initialShared() Bool { false }", "initialShared() Bool { true }", 1))
	r, out := populationCommand(t, dir, verify.Counterexample, prove...)
	if r.Failed != "global" || len(*r.Trace) != 0 || !strings.Contains(out, `"trace":[]`) {
		t.Fatal(out)
	}
}

func TestPopulationLargeOrbit(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), populationFixture(t, "delivery"))
	r, _ := populationCommand(t, dir, verify.Exhaustive, "explore", "model.gt", "--population", "Delivery", "--size", "10", "--symmetry", "auto")
	if r.Checked != 3003 || r.Scope.Size != 10 {
		t.Fatal(r)
	}
}

func TestPopulationFlags(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), populationFixture(t, "writers"))
	for _, args := range [][]string{
		{"explore", "--population", "Writers"}, {"explore", "--size", "2"}, {"explore", "--population", "Writers", "--size", "0"},
		{"explore", "--population", "Writers", "--size", "1025"}, {"explore", "--population", "Writers", "--size", "2", "--contract", "x"},
		{"explore", "--population", "Writers", "--size", "3", "--replay", "x", "--symmetry", "auto"},
		{"prove", "--population", "Writers", "--composition", "Other"}, {"prove", "--population", "Writers", "--invariant", "safe"},
		{"prove", "--population", "Writers", "--size", "2"}, {"prove", "--population", "Writers", "--population", "Writers"},
	} {
		if out, _, status := toolsCommand(t, dir, "", append(args, "model.gt")...); status == 0 || out != "" {
			t.Fatalf("accepted %v: %s", args, out)
		}
	}
}
