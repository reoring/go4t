package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/recipe"
)

func TestDiffAPICodeSwap(t *testing.T) {
	dir := t.TempDir()
	model, err := filepath.Abs("../../controller/example/policies/publication/requirements.gt")
	if err != nil {
		t.Fatal(err)
	}
	binding := filepath.Join(filepath.Dir(model), "binding.json")
	changed := toolsWrite(t, filepath.Join(dir, "swapped.json"), `{"kind":"Publication","plural":"publications","events":{"Approve":"P","Publish":"A"}}`)
	snapshot := toolsWrite(t, filepath.Join(dir, "object.json"), `{"apiVersion":"machines.go4t.dev/v1","kind":"Publication","metadata":{"namespace":"default","name":"paper"},"spec":{"events":"AP"},"status":{"phase":"Live"}}`)
	args := []string{"diff", "--before", model, "--after", model, "--before-binding", binding, "--after-binding", changed, "--before-objects", snapshot}
	out, diag, code := toolsCommand(t, dir, "", append(args, "--json")...)
	var report recipe.APIReport
	if code != 1 || diag != "" || json.Unmarshal([]byte(out), &report) != nil || report.Model == nil || report.Version != 1 || report.Profile != "history-api" {
		t.Fatalf("expected incompatibility report: %d %s %s", code, out, diag)
	}
	if !report.Model.Backward.Compatible || report.Before.CRDSHA256 != report.After.CRDSHA256 || report.Backward.Compatible || report.Rollback.Compatible || report.Rollback.Stored != nil {
		t.Fatalf("wire change hidden by model/schema equivalence: %s", out)
	}
	s := report.Backward.Stored
	if s == nil || s.Checked != 1 || s.Incompatible != 1 || len(s.Findings) != 1 || s.Findings[0].Name != "paper" {
		t.Fatalf("snapshot not checked: %s", out)
	}
	out, diag, code = toolsCommand(t, dir, "", args...)
	for _, fragment := range []string{"API backward: INCOMPATIBLE", "CODE_REASSIGNED", `history="A"`, "default/paper", "1 checked, 1 incompatible", "Stored objects: not checked"} {
		if code != 1 || diag != "" || !strings.Contains(out, fragment) {
			t.Fatalf("want %q: %d %s %s", fragment, code, out, diag)
		}
	}
}

func TestDiffAPIInvalidInputs(t *testing.T) {
	dir := t.TempDir()
	model, err := filepath.Abs("../../controller/example/policies/publication/requirements.gt")
	if err != nil {
		t.Fatal(err)
	}
	binding := filepath.Join(filepath.Dir(model), "binding.json")
	wrong := filepath.Join(filepath.Dir(model), "..", "configmap", "binding.json")
	empty := toolsWrite(t, filepath.Join(dir, "missing.json"), "")
	for _, opts := range [][]string{
		{"--before-binding", binding}, {"--after-binding", binding}, {"--after-objects", empty},
		{"--before-binding", binding, "--after-binding", binding, "--before-binding", binding},
		{"--before-binding", wrong, "--after-binding", binding},
		{"--before-binding", binding, "--after-binding", binding, "--after-objects", empty},
	} {
		args := append([]string{"diff", "--before", model, "--after", model, "--json"}, opts...)
		out, diag, code := toolsCommand(t, dir, "", args...)
		if code == 0 || out != "" || diag == "" {
			t.Fatalf("%q: invalid inputs returned evidence: %d %s %s", opts, code, out, diag)
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("unexpected output files: %v %v", files, err)
	}
}
