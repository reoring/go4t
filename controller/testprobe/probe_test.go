package testprobe_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Exercise the installed CLI boundary in a private copy. The ordinary tests
// still pass on both mutations: one skips a precondition only on populated
// maps, the other ignores expiry without affecting a pause.
func TestProbeCLI(t *testing.T) {
	dir := t.TempDir()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(dir, "go4t")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", cli, "github.com/reoring/go4t/cmd/go4t")
	if data, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, data)
	}
	if err := os.CopyFS(dir, os.DirFS("../testdata/observe")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		data, err := os.ReadFile(filepath.Join("..", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(program string, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(t.Context(), program, args...)
		cmd.Dir = dir
		cmd.Env = append(cmd.Environ(), "GOWORK=off")
		return cmd.CombinedOutput()
	}
	if data, err := run("go", "mod", "edit", "-replace=github.com/reoring/go4t="+root); err != nil {
		t.Fatalf("edit temporary module: %v: %s", err, data)
	}
	file := filepath.Join(dir, "cleanup.go")
	baseline, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ mode, from, to string }{
		{"observe", "return cl.Delete", "if len(obj.Data) > 0 { pre.UID = nil }; return cl.Delete"},
		{"amplify", `paused || obj.Data["state"] == "expired"`, "paused"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			args := []string{tc.mode, "."}
			if tc.mode == "amplify" {
				args = append(args, "--plan", "changes.amp")
			}
			for _, want := range []string{"TESTED", "VIOLATION"} {
				source := baseline
				if want == "VIOLATION" {
					source = bytes.Replace(baseline, []byte(tc.from), []byte(tc.to), 1)
				}
				if err := os.WriteFile(file, source, 0600); err != nil {
					t.Fatal(err)
				}
				if want == "VIOLATION" {
					if data, err := run("go", "test", "-count=1", "."); err != nil {
						t.Fatalf("mutation is already detected: %v: %s", err, data)
					}
				}
				data, err := run(cli, args...)
				var report struct{ Verdict string }
				var exit *exec.ExitError
				if json.Unmarshal(data, &report) != nil || report.Verdict != want || (want == "TESTED" && err != nil) || (want == "VIOLATION" && (!errors.As(err, &exit) || exit.ExitCode() != 1)) {
					t.Fatalf("%s: expected %s, got %v: %s", tc.mode, want, err, data)
				}
			}
		})
	}
}
