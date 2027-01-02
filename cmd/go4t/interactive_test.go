package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/machinesynth"
)

func TestInteractiveOptions(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.gt")
	for _, flags := range [][]string{
		{"--answer", "Live,Revoke=Live"}, {"--json"}, {"--json=false"}, {"--interactive=false"},
		{"--interactive", "-o="}, {"--interactive", "--plan", "auto"},
		{"--interactive", "--bundle", "new"}, {"--interactive", "--check-bundle", "old"},
		{"--interactive", "--depth=0"}, {"--interactive", "--against="},
		{"--interactive", "--domain="}, {"--interactive", "--emit-go="},
		{"--interactive", "--limit=1000000"}, {"--interactive", "--timeout=30s"},
		{"--interactive=false", "--against", ".", "--func", "decide", "--emit-go", "new"},
		{"--json=false", "--bundle", "new"},
	} {
		args := append([]string{"synth", missing}, flags...)
		if err := run(args); err == nil || !strings.Contains(err.Error(), "--interactive") {
			t.Errorf("%v: expected interactive mode error before loading input, got %v", args, err)
		}
	}
	for _, value := range []string{"", "Live=Live", "Live,Revoke", ",Revoke=Live", "Live,=Live", "Live,Revoke=", "Live,Revoke=Live=Waiting", "Live,Revoke,Approve=Live"} {
		if err := run([]string{"synth", missing, "--interactive", "--answer", value}); err == nil || !strings.Contains(err.Error(), "answer") {
			t.Errorf("invalid --answer %q: %v", value, err)
		}
	}
	for _, flag := range []string{"--interactive", "--answer=Live,Revoke=Live", "--json"} {
		if err := run([]string{"controller", missing, flag, "-o", "new"}); err == nil || os.IsNotExist(err) {
			t.Errorf("controller accepted %s: %v", flag, err)
		}
	}
}

func interactiveFixture(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile("../../controller/example/policies/publication-open/requirements.gt")
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	toolsWrite(t, filepath.Join(dir, "open.gt"), source)
	return source
}

func TestInteractiveJSONReview(t *testing.T) {
	dir := t.TempDir()
	original := interactiveFixture(t, dir)
	// Even a valid choice waiting on stdin must leave the question pending.
	out, diag, code := toolsCommand(t, dir, "Live\n", "synth", "open.gt", "--interactive", "--json", "-o", "new/review")
	var pending machinesynth.Interaction
	if code != 1 || diag != "" || json.Unmarshal([]byte(out), &pending) != nil || pending.Outcome != "UNDERSPECIFIED" || pending.Pending == nil {
		t.Fatalf("pending: exit %d: %s %s", code, out, diag)
	}
	options := []machinesynth.Option{{Next: "Waiting", Remaining: 1}, {Next: "Approved", Remaining: 1}, {Next: "Live", Remaining: 1}}
	if q := pending.Pending; q.State != "Live" || q.Event != "Revoke" || q.Candidates != 3 || !slices.Equal(q.Options, options) || len(pending.Decisions) != 0 {
		t.Fatalf("unexpected question: %s", out)
	}
	if _, err := os.Lstat(filepath.Join(dir, "new")); !os.IsNotExist(err) {
		t.Fatalf("pending dialogue started publication: %v", err)
	}
	out, diag, code = toolsCommand(t, dir, "", "synth", "--interactive", "--answer", "Live,Revoke=Live", "--json", "-o", "new/review", "open.gt")
	var done machinesynth.Interaction
	if code != 0 || diag != "" || json.Unmarshal([]byte(out), &done) != nil || done.Outcome != "SYNTHESIZED" || done.Pending != nil || done.History == nil {
		t.Fatalf("answered: exit %d: %s %s", code, out, diag)
	}
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if string(read("open.gt")) != original || string(read("new/review/report.json")) != out || len(done.Decisions) != 1 || done.Decisions[0].Next != "Live" || done.Decisions[0].Remaining != 1 {
		t.Fatalf("input changed or decision not preserved: %s", out)
	}
	refined := read("new/review/requirements.gt")
	want := strings.TrimSuffix(original, "\n") + "\n//go4t:transition Live Revoke Live\n"
	if string(refined) != want || done.InputSHA256 != abstractSHA([]byte(original)) || done.RequirementsSHA256 != abstractSHA(refined) {
		t.Fatalf("refinement or provenance mismatch: %s\n%s", refined, out)
	}
	ir := read("new/review/machine.ir.json")
	var machine machinesynth.FiniteIR
	if err := json.Unmarshal(ir, &machine); err != nil || !slices.Contains(machine.Rows, [3]string{"Live", "Revoke", "Live"}) {
		t.Fatalf("decision missing from machine: %s (%v)", ir, err)
	}
	encoded, err := json.MarshalIndent(machine, "", "  ")
	if err != nil || !bytes.Equal(ir, append(encoded, '\n')) {
		t.Fatalf("machine IR differs from generator encoding: %s (%v)", ir, err)
	}
	if stdout, stderr, status := toolsCommand(t, dir, "", "check", "new/review/source/machine.gt"); status != 0 {
		t.Fatalf("uncheckable emitted machine: %d %s %s", status, stdout, stderr)
	}
}

func TestInteractiveTerminal(t *testing.T) {
	dir := t.TempDir()
	original := interactiveFixture(t, dir)
	for _, tc := range []struct{ input, next string }{
		{"\n0\n4\nunknown\n2\n", "Approved"}, {"Live\n", "Live"},
	} {
		out, diag, code := toolsCommand(t, dir, tc.input, "synth", "open.gt", "--interactive")
		want := strings.TrimSuffix(original, "\n") + "\n//go4t:transition Live Revoke " + tc.next + "\n"
		if code != 0 || out != want {
			t.Fatalf("answer %q: exit %d: %s %s", tc.input, code, out, diag)
		}
		for _, name := range []string{"Revoke", "Waiting", "Approved", "Live"} {
			if !strings.Contains(diag, name) {
				t.Errorf("missing %s in offered choices: %s", name, diag)
			}
		}
	}
}

func TestInteractiveRefusesPartialReview(t *testing.T) {
	dir := t.TempDir()
	original := interactiveFixture(t, dir)
	for _, tc := range []struct {
		stdin string
		flags []string
	}{
		{"", nil}, {"invalid\n", nil}, {"cancel\nLive\n", nil},
		{"Live\n", []string{"--answer", "Waiting,Approve=Approved"}},
		{"Live\n", []string{"--answer", "Live,Revoke=Unknown"}},
		{"", []string{"--json", "--answer", "Live,Revoke=Live", "--answer", "Live,Revoke=Waiting"}},
	} {
		args := append([]string{"synth", "open.gt", "--interactive", "-o", "new/review"}, tc.flags...)
		out, diag, code := toolsCommand(t, dir, tc.stdin, args...)
		if code == 0 || out != "" || diag == "" {
			t.Fatalf("%v stdin %q: exit %d: %s %s", args, tc.stdin, code, out, diag)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || entries[0].Name() != "open.gt" {
			t.Fatalf("partial output: %v (%v)", entries, err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "existing"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, dest := range []string{"open.gt", "existing"} {
		out, diag, code := toolsCommand(t, dir, "", "synth", "open.gt", "--interactive", "--answer", "Live,Revoke=Live", "-o", dest)
		if code == 0 || out != "" || !strings.Contains(diag, "refusing") {
			t.Fatalf("collision %q: exit %d: %s %s", dest, code, out, diag)
		}
	}
	if data, err := os.ReadFile(filepath.Join(dir, "open.gt")); err != nil || string(data) != original {
		t.Fatalf("input changed: %s (%v)", data, err)
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "existing")); err != nil || len(entries) != 0 {
		t.Fatalf("existing directory changed: %v (%v)", entries, err)
	}
}
