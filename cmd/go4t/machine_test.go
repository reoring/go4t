package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestControllerMachineOptions(t *testing.T) {
	for _, args := range [][]string{
		{"controller", "in.gt", "--machine-binding", "b.json"},
		{"controller", "in.gt", "--machine-binding=", "-o", "out"},
		{"controller", "in.gt", "--machine-binding", "a", "--machine-binding", "b", "-o", "out"},
		{"controller", "in.gt", "--machine-binding", "a", "--bundle", "out", "-o", "out"},
		{"synth", "in.gt", "--machine-binding", "a", "-o", "out"},
	} {
		if err := run(args); err == nil || strings.Contains(err.Error(), "no such file") {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func TestControllerMachineRefusesPartialOutput(t *testing.T) {
	dir := toolsModule(t)
	model, err := filepath.Abs("../../internal/machinesynth/testdata/publication.gt")
	if err != nil {
		t.Fatal(err)
	}
	binding := toolsWrite(t, filepath.Join(dir, "binding.json"), `{"kind":"Notice","plural":"notices","events":{"Approve":"X","Publish":"Y"}}`)
	mixed := toolsWrite(t, filepath.Join(dir, "mixed.gt"), "package p\n//go4t:owned-config-map example.org/api.Message Spec.Enabled Spec.Value text\n")
	bad := toolsWrite(t, filepath.Join(dir, "wrong.json"), `{"kind":"Notice","plural":"notices","events":{"Toggle":"T","Refresh":"R"}}`)
	for _, path := range []string{"bad name", "end.", "bad@v1", "vendor/app"} {
		out, diag, status := toolsCommand(t, dir, "", "controller", model, "--machine-binding", binding, "-o", path)
		if status == 0 || out != "" || !strings.Contains(diag, "invalid Go import path") {
			t.Fatalf("%q: status %d, %s %s", path, status, out, diag)
		}
		if _, err := os.Lstat(filepath.Join(dir, path)); !os.IsNotExist(err) {
			t.Fatalf("published %q: %v", path, err)
		}
	}
	out := filepath.Join(dir, "new")
	if err := os.Mkdir(out, 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ model, binding, want string }{
		{model, binding, "refusing to replace"},
		{mixed, binding, "directives"},
		{model, bad, "alphabet"},
		// A module without the controller runtime cannot compile the package.
		{model, binding, "check generated operator"},
	} {
		stdout, stderr, status := toolsCommand(t, dir, "", "controller", tc.model, "--machine-binding", tc.binding, "-o", out)
		if status == 0 || stdout != "" || !strings.Contains(stderr, tc.want) {
			t.Fatalf("want %q, got exit %d: %s %s", tc.want, status, stdout, stderr)
		}
		if tc.want == "refusing to replace" {
			if err := os.Remove(out); err != nil {
				t.Fatalf("existing empty directory changed: %v", err)
			}
		} else if _, err := os.Lstat(out); !os.IsNotExist(err) {
			t.Fatalf("published failed machine: %v", err)
		}
		if paths, err := filepath.Glob(filepath.Join(dir, ".go4t-review-*")); err != nil || len(paths) != 0 {
			t.Fatalf("staging left behind: %v %v", paths, err)
		}
	}
}
