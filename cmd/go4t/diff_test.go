package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/machinesynth"
	"github.com/reoring/go4t/verify"
)

func TestDiffPublication(t *testing.T) {
	dir := t.TempDir()
	policy := func(name string) string {
		data, err := os.ReadFile(filepath.Join("..", "..", "controller", "example", "policies", name, "requirements.gt"))
		if err != nil {
			t.Fatal(err)
		}
		return toolsWrite(t, filepath.Join(dir, name+".gt"), string(data))
	}
	old, newer := policy("publication"), policy("publication-revoke")
	out, diag, code := toolsCommand(t, dir, "", "diff", "--before", old, "--after", newer)
	if code != 0 || diag != "" {
		t.Fatalf("diff failed: %d %s %s", code, out, diag)
	}
	for _, fragment := range []string{"6 preserved, 3 added, 0 modified, 0 removed", "+ (Approved, Revoke) -> Waiting", "Shared histories: EQUIVALENT", "Backward: COMPATIBLE", "Rollback: INCOMPATIBLE", "Revoke (before: <unsupported>, after: Waiting)"} {
		if !strings.Contains(out, fragment) {
			t.Fatalf("missing %q in %s", fragment, out)
		}
	}
	out, diag, code = toolsCommand(t, dir, "", "diff", "--json", "--after", old, "--before", newer)
	var r machinesynth.DiffReport
	if code != 1 || diag != "" || json.Unmarshal([]byte(out), &r) != nil {
		t.Fatalf("expected a completed incompatible comparison: %d %s %s", code, out, diag)
	}
	data, err := os.ReadFile(old)
	if err != nil {
		t.Fatal(err)
	}
	if r.Version != 1 || r.Profile != "history" || r.After.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) || r.Before.Search.Tables != 19683 || r.After.Search.Tables != 729 || r.Shared.Verdict != verify.Exhaustive || r.Shared.Pairs != 3 || r.Transitions.Removed != 3 || r.Backward.Compatible || !r.Rollback.Compatible || r.Backward.Witness == nil || !slices.Equal(r.Backward.Witness.Events, []string{"Revoke"}) {
		t.Fatalf("incorrect rollback evidence: %s", out)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("diff wrote to working directory: %v %v", entries, err)
	}
}

func TestDiffBehaviorChange(t *testing.T) {
	const toggle = `package demo
type State = Off | On deriving Eq
type Event = Toggle deriving Eq
func initial() State { Off }
func goal(s State) Bool { s == On }
func receipt(p Bool, s State, e Event, n State) Bool { !p }
func safe(p Bool, s State, e Event, n State) Bool { (s == On) == p }
func retain(s State, n State) Bool { true }`
	dir := t.TempDir()
	before := toolsWrite(t, filepath.Join(dir, "toggle.gt"), toggle)
	after := toolsWrite(t, filepath.Join(dir, "sticky.gt"), strings.Replace(toggle, "!p", "true", 1))
	out, diag, code := toolsCommand(t, dir, "", "diff", "--before", before, "--after", after)
	if code != 1 || diag != "" || !strings.Contains(out, "~ (On, Toggle): Off -> On") || !strings.Contains(out, "Witness: Toggle -> Toggle (before: Off, after: On)") || !strings.Contains(out, "Backward: INCOMPATIBLE") || !strings.Contains(out, "Rollback: INCOMPATIBLE") {
		t.Fatalf("missing regression: %d %s %s", code, out, diag)
	}
	for _, tc := range []struct{ source, reason string }{
		{strings.Replace(toggle, "!p", "false", 1), "CONFLICT"},
		{strings.Replace(toggle, "(s == On) == p", "true", 1), "UNDERSPECIFIED"},
		{strings.Replace(toggle, "Toggle deriving", "Toggle | B | C | D | E | F | G | H | I | J deriving", 1), "BOUNDED"},
	} {
		bad := toolsWrite(t, filepath.Join(dir, "bad.gt"), tc.source)
		out, diag, code := toolsCommand(t, dir, "", "diff", "--json", "--before", before, "--after", bad)
		if code == 0 || out != "" || !strings.Contains(diag, "after:") || !strings.Contains(diag, tc.reason) {
			t.Errorf("expected %s, got %d %s %s", tc.reason, code, out, diag)
		}
	}
}

func TestDiffRejectsInvalidInputs(t *testing.T) {
	dir := t.TempDir()
	bad := toolsWrite(t, filepath.Join(dir, "input.gt"), `{"version":1,"name":"step"}`)
	for _, args := range [][]string{
		{"--before", bad}, {"--after", bad}, {"--before=", "--after", bad},
		{"--before", bad, "--before", bad, "--after", bad}, {"--before", bad, "--after", bad, "extra"},
		{"--before", bad, "--after", bad, "--json"}, {"--before", bad, "--after", bad, "--machine-binding", "x"},
	} {
		out, diag, code := toolsCommand(t, dir, "", append([]string{"diff"}, args...)...)
		if code == 0 || out != "" || diag == "" {
			t.Errorf("%v: unexpected evidence or missing error: %d %q %q", args, code, out, diag)
		}
	}
}
