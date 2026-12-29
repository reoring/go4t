package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/induction"
	"github.com/reoring/go4t/verify"
)

func inductionInput(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "induction", name+".gt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func proveCLI(t *testing.T, dir string, want verify.Verdict, args ...string) (induction.Report, string) {
	t.Helper()
	out, diag, status := toolsCommand(t, dir, "", append([]string{"prove"}, args...)...)
	var r induction.Report
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Verdict != want || (status == 0) != (want == verify.Proved) {
		t.Fatalf("prove %v: want %s, exit %d: %s\n%s", args, want, status, diag, out)
	}
	if want != verify.Counterexample && r.Events != nil {
		t.Fatalf("non-path reported as a trace: %s", out)
	}
	if want != verify.Proved && (r.ProofFile != "" || r.ExecutionLength != "" || len(r.Artifacts) != 0) {
		t.Fatalf("advertised an unproved bundle: %s", out)
	}
	return r, out
}

func TestProveInductionAndPublication(t *testing.T) {
	dir := toolsModule(t)
	source := inductionInput(t, "delivery")
	toolsWrite(t, filepath.Join(dir, "delivery.gt"), source)
	if out, diag, code := toolsCommand(t, dir, "", "test", "delivery.gt"); code != 0 || !strings.Contains(out, "PASS testDeliveryAndReopen") {
		t.Fatalf("positive delivery and reopen: %s%s", out, diag)
	}
	direct, _ := proveCLI(t, dir, verify.Unknown, "delivery.gt", "--emit-proof", "proof")
	if direct.Reason != "NOT_INDUCTIVE" || direct.Observation == nil || direct.Reachability == nil || direct.Reachability.Verdict != verify.Exhaustive || direct.Witness == nil || direct.Witness.Event != "Arrive" || !direct.Witness.Before["closed"] || !direct.Witness.Before["pending"] || direct.Witness.Before["invalidated"] || !direct.Witness.After["visible"] {
		t.Fatalf("expected a spurious induction witness: %+v", direct.Observation)
	}
	if _, err := os.Lstat(filepath.Join(dir, "proof")); !os.IsNotExist(err) {
		t.Fatal("published before obtaining a proof")
	}
	r, out := proveCLI(t, dir, verify.Proved, "delivery.gt", "--strengthen", "auto", "--emit-proof", "proof")
	if r.Observation == nil || !slices.Contains(r.Kept, "closed && pending => invalidated") || r.Direct == nil || r.Subject != direct.Subject || r.Proof.Region == r.Direct.Region || r.ExecutionLength != "unbounded" || r.Proof.Base != "PROVED" || r.Proof.Preservation != "PROVED" || r.Proof.Consequence != "PROVED" {
		t.Fatalf("missing strengthening evidence: %s", out)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "proof", "evidence.json")); err != nil || string(got) != out {
		t.Fatalf("published report differs: %v", err)
	}
	for _, name := range []string{"delivery.gt", r.ProofFile} {
		data, err := os.ReadFile(filepath.Join(dir, "proof", name))
		if err != nil || r.Artifacts[name] != fmt.Sprintf("%x", sha256.Sum256(data)) || name == "delivery.gt" && string(data) != source {
			t.Fatalf("wrong artifact %q: %v", name, err)
		}
	}
	if out, diag, code := toolsCommand(t, dir, "", "check", "proof"); code != 0 {
		t.Fatalf("independent check: %s%s", out, diag)
	}
	if _, _, code := toolsCommand(t, dir, "", "prove", "delivery.gt", "--strengthen", "auto", "--emit-proof", "proof"); code == 0 {
		t.Fatal("replaced existing proof")
	}
	// Adding a valid, inert event must invalidate the old coverage proof.
	added := strings.Replace(source, "Reopen deriving", "Reopen | Pause deriving", 1)
	added = strings.Replace(added, "match e {", "match e {\n    Pause => s", 1)
	toolsWrite(t, filepath.Join(dir, "proof", "delivery.gt"), added)
	if _, diag, code := toolsCommand(t, dir, "", "check", "proof"); code == 0 || !strings.Contains(diag, "Pause") {
		t.Fatalf("old proof failed to cover new constructor: %s", diag)
	}
}

func TestProveEvidenceAndBounds(t *testing.T) {
	dir := toolsModule(t)
	model := inductionInput(t, "delivery")
	file := filepath.Join(dir, "delivery.gt")
	toolsWrite(t, file, model)
	for _, limit := range []string{"--pairs", "--states"} {
		r, _ := proveCLI(t, dir, verify.Bounded, "delivery.gt", limit, "1")
		if r.Reason == "" {
			t.Fatalf("missing reason for %s", limit)
		}
	}
	toolsWrite(t, file, strings.Replace(model, "invalidated: s.pending", "invalidated: false", 1))
	bad, trace := proveCLI(t, dir, verify.Counterexample, "delivery.gt", "--strengthen", "auto")
	if bad.Events == nil || !slices.Equal(*bad.Events, []string{"Send", "Fence", "Arrive"}) {
		t.Fatalf("missing shortest safety trace: %s", trace)
	}
	toolsWrite(t, filepath.Join(dir, "bad.json"), trace)
	verificationCommand(t, dir, verify.Counterexample, "explore", "delivery.gt", "--replay", "bad.json")
	toolsWrite(t, file, strings.Replace(model, "State(false, false, false, false)", "State(true, false, false, true)", 1))
	initial, out := proveCLI(t, dir, verify.Counterexample, "delivery.gt")
	if initial.Events == nil || len(*initial.Events) != 0 || !bytes.Contains([]byte(out), []byte(`"events":[]`)) {
		t.Fatalf("unsafe initial state is a real empty trace: %s", out)
	}
}

func TestProveIsolatedFiles(t *testing.T) {
	dir := toolsModule(t)
	if err := os.Mkdir(filepath.Join(dir, "model"), 0o755); err != nil {
		t.Fatal(err)
	}
	toolsWrite(t, filepath.Join(dir, "model", "delivery.gt"), inductionInput(t, "delivery"))
	toolsWrite(t, filepath.Join(dir, "model", "more.gt"), `package delivery
func pendingIsFenced(s State) Bool { !s.closed || !s.pending || s.invalidated }
func hidden(s State) Bool { safe(s) }
law initialClosed() { initial().closed == false }
`)
	r, _ := proveCLI(t, dir, verify.Proved, "--invariant", "hidden", "--candidate", "pendingIsFenced", "--emit-proof", "bundle", "model")
	if r.Observation == nil || !slices.Equal(r.Kept, []string{"pendingIsFenced"}) || r.Target != "hidden" || len(r.Artifacts) != 3 {
		t.Fatalf("multi-file candidate: %+v", r)
	}
	if _, diag, code := toolsCommand(t, dir, "", "check", "bundle"); code != 0 {
		t.Fatal(diag)
	}
	if err := os.Symlink("model", filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"model/out", "alias/missing/out"} {
		if out, diag, status := toolsCommand(t, dir, "", "prove", "model", "--emit-proof", path); status == 0 || out != "" || !strings.Contains(diag, "outside") {
			t.Fatalf("nested output %s: %d %s%s", path, status, out, diag)
		}
	}
}

func TestProveDoesNotAssumeSuccessfulReuse(t *testing.T) {
	dir := toolsModule(t)
	model := inductionInput(t, "grants")
	// Denying even an eligible new use is not a successful implementation.
	toolsWrite(t, filepath.Join(dir, "deny.gt"), strings.Replace(model, "sameUse &&", "false &&", 1))
	out, diag, status := toolsCommand(t, dir, "", "prove", "deny.gt", "--emit-proof", "review")
	if status == 0 || out != "" || !strings.Contains(diag, "useAfterRotation") {
		t.Fatalf("model without a positive path passed: %d %s%s", status, out, diag)
	}
	if _, err := os.Stat(filepath.Join(dir, "review")); !os.IsNotExist(err) {
		t.Fatal("published despite a failed source law")
	}
}

func TestProveProtocolExamples(t *testing.T) {
	for _, tc := range []struct {
		name      string
		mutations [][2]string
	}{
		{"grants", [][2]string{
			{"Regrant => if s.fenced", "Regrant => if s.closing"},
			{"if s.reply && !s.fenced", "if s.reply"},
		}},
		{"inventory", [][2]string{{"s.needsB == s.hasB", "true"}}},
		{"source", [][2]string{{"done: s.unused || s.cleaned", "done: true"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := toolsModule(t)
			model := inductionInput(t, tc.name)
			file := toolsWrite(t, filepath.Join(dir, "model.gt"), model)
			r, _ := proveCLI(t, dir, verify.Proved, "model.gt")
			if r.Observation != nil {
				t.Fatal("a direct proof must not enumerate states")
			}
			if out, diag, code := toolsCommand(t, dir, "", "test", "model.gt"); code != 0 || !strings.Contains(out, "PASS test") {
				t.Fatalf("positive execution: %s%s", out, diag)
			}
			for _, mutation := range tc.mutations {
				toolsWrite(t, file, strings.Replace(model, mutation[0], mutation[1], 1))
				proveCLI(t, dir, verify.Counterexample, "model.gt")
			}
		})
	}
}
