package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify"
)

const abstractExample = `package sample
//go4t:progress Cleanup
//go4t:when pending
//go4t:eventually finished
//go4t:weak Patch
//go4t:conformance Wire
//go4t:observe boundary
//go4t:effects trace
//go4t:reads Read
//go4t:cost calls
//go4t:abstraction All
//go4t:preserve-invariant safe
//go4t:preserve-conformance Wire
//go4t:preserve-progress Cleanup
//go4t:predicate safe
//go4t:explain Patch TryPatch RejectPatch

type State = {armed: Bool, valid: Bool, hidden: Bool}
type Event = Corrupt | Patch | Retry
type Observation = {ready: Bool}
type Effect = Read | TryPatch | RejectPatch | CommitPatch
func initial() State { State(true, true, false) }
func pending(s State) Bool { s.armed }
func finished(s State) Bool { !s.armed }
func safe(s State) Bool { s.valid }
func boundary(s State) Observation { Observation(s.armed) }
func calls(s State, e Event, n State) Int { if s.armed { 1 } else { 0 } }
func trace(s State, e Event, n State) List[Effect] {
  match e {
    Patch if s.armed => if s.valid { [Read, TryPatch, CommitPatch] } else { [Read, TryPatch, RejectPatch] }
    _ => []
  }
}
func step(s State, e Event) State {
  match e {
    Corrupt => s{valid: false}
    Patch => s{armed: false}
    Retry => s{hidden: !s.hidden}
  }
}
`

type abstractTestReport struct {
	verification.AbstractionReport
	Pin string `json:"evidence_sha256"`
}

func abstractCLI(t *testing.T, dir string, args ...string) abstractTestReport {
	t.Helper()
	out, diag, code := toolsCommand(t, dir, "", append([]string{"abstract"}, args...)...)
	var r abstractTestReport
	if err := json.Unmarshal([]byte(out), &r); err != nil || code != 0 || r.Verdict != verify.Exhaustive || r.Exactness != verify.Exhaustive || r.Minimality != verify.Exhaustive || !contract.ValidSHA256(r.Subject) {
		t.Fatalf("%v failed: %v (%d) %s %s", args, err, code, diag, out)
	}
	return r
}

func TestAbstractReview(t *testing.T) {
	dir := toolsModule(t)
	file := toolsWrite(t, filepath.Join(dir, "input.gt"), abstractExample)
	args := []string{"input.gt", "--plan", "All", "--predicates", "auto"}
	generate := func(name string) abstractTestReport {
		return abstractCLI(t, dir, append(args, "--emit-model", name, "--emit-projection")...)
	}
	r := generate("one")
	if r.Counts.States != 8 || r.Counts.Classes != 4 || r.Counts.Edges != 12 || r.Diagnostics == nil || len(r.Diagnostics.Guards) != 1 || r.Diagnostics.Guards[0].Guard != "armed" || !contract.ValidSHA256(r.Pin) {
		t.Fatalf("unexpected review: %+v %+v", r, r.Diagnostics)
	}
	if second := generate("two"); second.Pin != r.Pin {
		t.Fatal("non-deterministic review")
	}
	if again := abstractCLI(t, dir, append(args, "--check", "one", "--pin", r.Pin)...); again.Pin != r.Pin || again.Subject != r.Subject {
		t.Fatal("recheck changed subject")
	}
	// Unsafe does not mean inexact. The emitted model retains the violation.
	check, safetyDiag, status := toolsCommand(t, dir, "", append([]string{"abstract"}, append(args, "--check-safety")...)...)
	var combined struct {
		Verdict verify.Verdict
		Safety  verify.Report
	}
	if status != 1 || json.Unmarshal([]byte(check), &combined) != nil || combined.Verdict != verify.Exhaustive || combined.Safety.Verdict != verify.Counterexample || !slices.Equal(combined.Safety.Events, []string{"Corrupt"}) {
		t.Fatalf("exactness must not hide a safety failure: %s %s", check, safetyDiag)
	}
	out, diag, code := toolsCommand(t, dir, "", "explore", "one/model", "--invariant", "safe")
	var violation verify.Report
	if code != 1 || json.Unmarshal([]byte(out), &violation) != nil || violation.Verdict != verify.Counterexample || !slices.Equal(violation.Events, []string{"Corrupt"}) {
		t.Fatalf("lost violation: %s %s", out, diag)
	}
	bad := func(args ...string) {
		t.Helper()
		out, diag, code := toolsCommand(t, dir, "", args...)
		if code == 0 || strings.Contains(diag, "panic:") {
			t.Fatalf("accepted or panicked: %v: %s %s", args, out, diag)
		}
	}
	bad("abstract", "input.gt", "--plan", "All", "--preserve-invariant", "safe")
	bad("abstract", "input.gt", "--plan", "All", "--emit-model", "one")
	bad("abstract", "input.gt", "--preserve-invariant", "safe", "--check", "one")
	bad("abstract", "input.gt", "--plan", "All", "--predicates", "auto", "--check", "one", "--pin", strings.Repeat("0", 64))
	bad("explore", "input.gt", "--using-abstraction", "one")
	for _, name := range []string{"certificate.json", "quotient.json", "explanations.json", "evidence.json", abstractSource, "projection.gt"} {
		path := filepath.Join(dir, "one", name)
		original, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		toolsWrite(t, path, string(original)+" ")
		bad("abstract", "input.gt", "--plan", "All", "--predicates", "auto", "--check", "one")
		toolsWrite(t, path, string(original))
	}
	// Rehash a false safety label. No external pin: the checker must still
	// re-evaluate the original functions rather than trusting the manifest.
	review, err := loadAbstract(filepath.Join(dir, "one"), r.Pin)
	if err != nil {
		t.Fatal(err)
	}
	review.artifact.Quotient.Rows[0].Label.Safety[0] = false
	graph, err := abstractJSON(review.artifact.Quotient)
	if err != nil {
		t.Fatal(err)
	}
	review.manifest.Digests["quotient.json"] = abstractSHA(graph)
	manifest, err := abstractJSON(review.manifest)
	if err != nil {
		t.Fatal(err)
	}
	toolsWrite(t, filepath.Join(dir, "one", "quotient.json"), string(graph))
	toolsWrite(t, filepath.Join(dir, "one", "evidence.json"), string(manifest))
	bad("abstract", "input.gt", "--plan", "All", "--predicates", "auto", "--check", "one")
	toolsWrite(t, file, abstractExample+"\n// same behavior, changed source\n")
	bad("abstract", "input.gt", "--plan", "All", "--predicates", "auto", "--check", "two")
}

func TestAbstractLimits(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "gate.gt"), traceGate)
	for _, tc := range []struct{ flag, value string }{{"--depth", "0"}, {"--edges", "2"}, {"--states", "1"}, {"--certificate-limit", "1"}} {
		out, diag, code := toolsCommand(t, dir, "", "abstract", "gate.gt", "--preserve-conformance", "Publish", tc.flag, tc.value, "--emit-model", "cut")
		var r abstractTestReport
		if code != 1 || json.Unmarshal([]byte(out), &r) != nil || r.Verdict != verify.Bounded {
			t.Fatalf("%s: %s %s", tc.flag, out, diag)
		}
		if _, err := os.Stat(filepath.Join(dir, "cut")); !os.IsNotExist(err) {
			t.Fatal("published a cut graph")
		}
	}
	r := abstractCLI(t, dir, "gate.gt", "--preserve-conformance", "Publish", "--emit-model", "complete")
	if r.Counts.Classes != 2 || r.Counts.Edges != 3 {
		t.Fatalf("refusal became silent: %+v", r)
	}
}

func TestAbstractFinalizer(t *testing.T) {
	dir := toolsModule(t)
	root, err := filepath.Abs("../../controller/finalizer/model")
	if err != nil {
		t.Fatal(err)
	}
	r := abstractCLI(t, dir, root, "--preserve-progress", "Cleanup", "--emit-model", "review")
	if r.Counts.States != 748 || r.Counts.Transitions != 11220 || r.Counts.Classes != 32 || r.Counts.Edges != 480 {
		t.Fatal(r.Counts)
	}
	args := []string{root, "--progress", "Cleanup", "--using-abstraction", "review", "--abstraction-pin", r.Pin}
	search, raw := progressCLI(t, dir, verify.Counterexample, 1, append(args, "--suggest-fairness")...)
	if search.Checked != 32 || search.Suggestion == nil || !search.Suggestion.Minimal || len(search.Suggestion.Weakened) != 4 {
		t.Fatal(raw)
	}
	toolsWrite(t, filepath.Join(dir, "trace.json"), raw)
	replayed, _ := progressCLI(t, dir, verify.Counterexample, 1, root, "--progress", "Cleanup", "--replay", "trace.json")
	if replayed.TraceDigest != search.TraceDigest {
		t.Fatal("unreplayable lifted loop")
	}
	progressCLI(t, dir, verify.Exhaustive, 0, append(args, "--fairness", "declared")...)
	gated, _ := progressCLI(t, dir, verify.Exhaustive, 1, append(args, "--fairness", "declared", "--contract", filepath.Join(root, "cleanup.json"))...)
	if gated.Contract == nil || gated.Contract.Gate != contract.Blocked {
		t.Fatal("abstraction bypassed external assumptions")
	}
	progressCLI(t, dir, verify.Exhaustive, 0, "review/model", "--progress", "Cleanup", "--fairness", "declared")
}
