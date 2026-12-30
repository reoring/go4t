package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/symbolic"
	"github.com/reoring/go4t/verify"
)

func cegarCLI(t *testing.T, dir string, want verify.Verdict, args ...string) symbolic.Report {
	t.Helper()
	out, diag, status := toolsCommand(t, dir, "", append([]string{"prove", args[0], "--engine", "cegar"}, args[1:]...)...)
	var r symbolic.Report
	if json.Unmarshal([]byte(out), &r) != nil || r.Verdict != want || (status == 0) != (want == verify.Proved) || (r.Events != nil) != (want == verify.Counterexample) {
		t.Fatalf("cegar %v want %s, exit=%d\n%s\n%s", args, want, status, out, diag)
	}
	if want == verify.Proved && (r.Proof.Base != "PROVED" || r.Proof.Preservation != "PROVED" || r.Proof.Consequence != "PROVED" || r.ExecutionLength != "unbounded") {
		t.Fatal(out)
	}
	if want != verify.Proved && (r.ProofFile != "" || r.ExecutionLength != "" || len(r.Artifacts) != 0) {
		t.Fatalf("claimed rejected bundle: %s", out)
	}
	return r
}

func cegarSource(t *testing.T, fixture string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", fixture))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func cegarReject(t *testing.T, dir string, args ...string) {
	t.Helper()
	out, diag, code := toolsCommand(t, dir, "", append([]string{"prove"}, args...)...)
	if code == 0 || strings.Contains(diag, "panic:") {
		t.Fatalf("accepted or crashed: %v: %s %s", args, out, diag)
	}
}

func TestSymbolicReservation(t *testing.T) {
	dir := toolsModule(t)
	src := cegarSource(t, "symbolic/reservation/model.gt")
	file := toolsWrite(t, filepath.Join(dir, "model.gt"), src)
	r := cegarCLI(t, dir, verify.Proved, "model.gt", "--emit-proof", "review", "--emit-discovery", "search")
	if r.Direct == nil || r.Direct.Preservation == "PROVED" || len(r.Discovery.Refinements) == 0 || r.Discovery.SMTUsed || r.Discovery.Work.Steps == 0 {
		t.Fatalf("missing refinement: %+v", r)
	}
	t.Logf("reservation: region=%s branches=%d work=%+v", r.Proof.Region, r.Proof.Branches, r.Discovery.Work)
	for _, part := range []string{"predicates", "relation", "refinements", "counterexamples", "region", "metrics"} {
		b, err := os.ReadFile(filepath.Join(dir, "search", part+".json"))
		if err != nil || !json.Valid(b) {
			t.Fatalf("missing discovery %s: %v", part, err)
		}
	}
	if out, diag, status := toolsCommand(t, dir, "", "check", "review"); status != 0 {
		t.Fatalf("ordinary independent check: %s %s", out, diag)
	}
	rechecked := cegarCLI(t, dir, verify.Proved, "model.gt", "--check", "review")
	if rechecked.Subject != r.Subject || rechecked.Discovery.Work.States != 0 || rechecked.Discovery.Work.Queries != 0 {
		t.Fatalf("rechecked through search: %+v", rechecked)
	}
	for _, args := range [][]string{{"--emit-proof", "review"}, {"--candidate", "safe"}, {"--strengthen", "auto"}, {"--pairs", "1"}, {"--population", "Members"}, {"--composition", "Group"}, {"--predicate", "oops", "--check", "review"}, {"--backend", "hybrid", "--check", "review"}, {"--emit-discovery", "same", "--emit-proof", "same"}, {"--check", "review", "--require-simulation"}} {
		cegarReject(t, dir, append([]string{"model.gt", "--engine", "cegar"}, args...)...)
	}
	cegarReject(t, dir, "model.gt", "--predicate", "safe")
	for _, args := range [][]string{{"--refinements", "0"}, {"--states", "1"}, {"--edges", "1"}, {"--predicates-limit", "1"}, {"--proof-limit", "1"}, {"--timeout", "1ns"}} {
		cut := cegarCLI(t, dir, verify.Bounded, append([]string{"model.gt", "--emit-proof", "cut"}, args...)...)
		if cut.Reason == "" {
			t.Fatalf("unclassified cut %v", args)
		}
		if _, err := os.Stat(filepath.Join(dir, "cut")); !os.IsNotExist(err) {
			t.Fatal("published incomplete proof")
		}
	}
	proofPath := filepath.Join(dir, "review", r.ProofFile)
	proof, err := os.ReadFile(proofPath)
	if err != nil {
		t.Fatal(err)
	}
	// A second true theorem still must not be accepted as the certificate,
	// even after recomputing the supplied digest.
	other := append(bytes.Clone(proof), []byte("\nlaw unrelated() { true } proof { refl }\n")...)
	toolsWrite(t, proofPath, string(other))
	r.Artifacts[r.ProofFile] = abstractSHA(other)
	evidence, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	toolsWrite(t, filepath.Join(dir, "review", "evidence.json"), string(evidence)+"\n")
	cegarReject(t, dir, "model.gt", "--engine", "cegar", "--check", "review")
	bad := strings.Replace(src, "Advance => s{current: s.current + 1, pending: false}", "Advance => s{current: s.current + 1}", 1)
	toolsWrite(t, file, bad)
	fail := cegarCLI(t, dir, verify.Counterexample, "model.gt", "--emit-proof", "failed")
	if !slices.Equal(*fail.Events, []string{"Issue", "Advance", "Deliver"}) {
		t.Fatal(*fail.Events)
	}
	trace, err := json.Marshal(fail)
	if err != nil {
		t.Fatal(err)
	}
	toolsWrite(t, filepath.Join(dir, "witness.json"), string(trace))
	verificationCommand(t, dir, verify.Counterexample, "explore", "model.gt", "--replay", "witness.json")
	cegarCLI(t, dir, verify.Bounded, "model.gt", "--replay-steps", "1")
	if _, err := os.Stat(filepath.Join(dir, "failed")); !os.IsNotExist(err) {
		t.Fatal("published unsafe proof")
	}
}

func TestSymbolicGenericProfiles(t *testing.T) {
	dir := toolsModule(t)
	src := cegarSource(t, "symbolic/reservation/model.gt")
	file := filepath.Join(dir, "gate.gt")
	renamed := strings.NewReplacer("current", "epoch", "request", "slot", "pending: Bool, revoked: Bool", "denied: Bool, queued: Bool", "pending", "queued", "revoked", "denied", "sent", "done", "Issue | Advance | Revoke | Deliver", "Deliver | Revoke | Advance | Issue").Replace(src)
	renamed = strings.Replace(renamed, "s.queued && !s.denied", "canSend(s)", 1) + "\nfunc canSend(s State) Bool { !s.denied && s.queued }\n"
	toolsWrite(t, file, renamed)
	r := cegarCLI(t, dir, verify.Proved, "gate.gt", "--predicate", "canSend", "--emit-proof", "renamed")
	if r.Direct == nil || len(r.Discovery.Refinements) == 0 {
		t.Fatal("reservation needs strengthening")
	}
	if out, diag, status := toolsCommand(t, dir, "", "check", "renamed"); status != 0 {
		t.Fatal(out, diag)
	}
	toolsWrite(t, file, src)
	cegarReject(t, dir, "--engine", "cegar", "--check", "renamed", "gate.gt")
	for _, width := range []int{0, 100} {
		model := inductionInput(t, "delivery")
		var fields, values strings.Builder
		for i := range width {
			fmt.Fprintf(&fields, ", bit%d: Bool", i)
			values.WriteString(", false")
		}
		model = strings.Replace(model, "visible: Bool}", "visible: Bool"+fields.String()+"}", 1)
		model = strings.Replace(model, "false, false, false, false)", "false, false, false, false"+values.String()+")", 1)
		toolsWrite(t, file, model)
		result := cegarCLI(t, dir, verify.Proved, "gate.gt", "--states", "256")
		t.Logf("irrelevant fields=%d region=%s branches=%d work=%+v", width, result.Proof.Region, result.Proof.Branches, result.Discovery.Work)
	}
	toolsWrite(t, file, strings.Replace(inductionInput(t, "delivery"), "invalidated: s.pending", "invalidated: false", 1))
	bad := cegarCLI(t, dir, verify.Counterexample, "gate.gt")
	if !slices.Equal(*bad.Events, []string{"Send", "Fence", "Arrive"}) {
		t.Fatal(*bad.Events)
	}
}

func TestSymbolicAllowedAndSimulation(t *testing.T) {
	dir := toolsModule(t)
	model := `package trigger
type State = {up: Bool}
type Event = Set | Idle
func initial() State { State(false) }
func safe(s State) Bool { !s.up }
func step(s State, e Event) State { match e { Set => State(true); Idle => s } }
func permitted(s State, e Event) Bool { match e { Set => false; Idle => true } }
`
	model = strings.ReplaceAll(model, "; ", "\n")
	file := toolsWrite(t, filepath.Join(dir, "trigger.gt"), model)
	r := cegarCLI(t, dir, verify.Proved, "trigger.gt", "--allowed", "permitted", "--require-simulation", "--emit-proof", "review")
	if r.Simulation.Verdict != verify.Proved || r.Simulation.Graph == nil {
		t.Fatalf("missing simulation: %+v", r)
	}
	cegarCLI(t, dir, verify.Proved, "trigger.gt", "--allowed", "permitted", "--require-simulation", "--check", "review")
	cegarReject(t, dir, "trigger.gt", "--engine", "cegar", "--check", "review")
	r.Simulation.Tactics = ""
	tampered, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	toolsWrite(t, filepath.Join(dir, "review", "evidence.json"), string(tampered)+"\n")
	cegarReject(t, dir, "trigger.gt", "--engine", "cegar", "--allowed", "permitted", "--require-simulation", "--check", "review")
	bad := cegarCLI(t, dir, verify.Counterexample, "trigger.gt")
	if !slices.Equal(*bad.Events, []string{"Set"}) {
		t.Fatal(*bad.Events)
	}
	toolsWrite(t, file, strings.Replace(model, "State(false)", "State(true)", 1))
	initial := cegarCLI(t, dir, verify.Counterexample, "trigger.gt")
	if len(*initial.Events) != 0 {
		t.Fatal("expected initial violation")
	}
}

func TestSymbolicHybridRecheck(t *testing.T) {
	if _, err := exec.LookPath("z3"); err != nil {
		t.Skip("requires z3 for discovery")
	}
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), cegarSource(t, "symbolic/reservation/model.gt"))
	r := cegarCLI(t, dir, verify.Proved, "model.gt", "--backend", "hybrid", "--emit-proof", "checked")
	if !r.Discovery.SMTUsed || r.Discovery.Work.Queries == 0 {
		t.Fatal("expected a solver-assisted refinement")
	}
	t.Logf("hybrid region=%s queries=%d", r.Proof.Region, r.Discovery.Work.Queries)
	t.Setenv("PATH", t.TempDir())
	cegarCLI(t, dir, verify.Proved, "model.gt", "--check", "checked")
	cegarCLI(t, dir, verify.Unsupported, "model.gt", "--backend", "hybrid")
}
