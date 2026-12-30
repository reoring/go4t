package abstraction

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/driver"
)

func TestCEGAR(t *testing.T) {
	cli := compiler(t)
	const model = "cegar/model.gt"
	if out, err := exec.Command(cli, "check", model).CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("go4t check %s: %v\n%s", model, err, out)
	}
	t.Logf("go4t check %s: initialIncluded, stepIncluded, safetyReflected (all views, both implementations)", model)

	// In particular, omitting the coarse edge to Bad would let the search
	// declare even the faulty implementation safe without any refinement.
	data, err := os.ReadFile(model)
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	for _, tc := range []struct{ law, before, after string }{
		{"initialIncluded", "func start() Block { Clear }", "func start() Block { Bad }"},
		{"stepIncluded", "a == _stale(v) && b == Bad", "a == Expired && b == Bad"},
		{"safetyReflected", "func safeBlock(b Block) Bool { b != Bad }", "func safeBlock(b Block) Bool { true }"},
	} {
		t.Run(tc.law, func(t *testing.T) {
			if strings.Count(source, tc.before) != 1 {
				t.Fatalf("cannot isolate %q", tc.before)
			}
			path := filepath.Join(t.TempDir(), "model.gt")
			if err := driver.WriteNew(path, []byte(strings.Replace(source, tc.before, tc.after, 1))); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command(cli, "check", path).CombinedOutput()
			exit, ok := err.(*exec.ExitError)
			text := string(out)
			if !ok || exit.ExitCode() != 1 || strings.Count(text, ": law ") != 1 ||
				!strings.Contains(text, "law "+tc.law+": stuck normal forms differ") || !strings.Contains(text, "counterexample: ") {
				t.Fatalf("want a counterexample to %s alone: %v\n%s", tc.law, err, text)
			}
			t.Logf("go4t check rejected %q -> %q:\n%s", tc.before, tc.after, text)
		})
	}

	// Search and replay call the same functions checked above, not Go copies.
	mod, err := driver.PrepareBuildModule("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mod.Close)
	if out, err := exec.Command(cli, "build", "--emit-go", filepath.Join(mod.Dir, "model"), "--package", "model", model).CombinedOutput(); err != nil {
		t.Fatalf("emit %s: %v\n%s", model, err, out)
	}
	search, err := os.ReadFile("cegar/search_test.go")
	if err != nil {
		t.Fatal(err)
	}
	if err := driver.WriteNew(filepath.Join(mod.Dir, "search_test.go"), search); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-count=1", "-v", ".")
	cmd.Dir = mod.Dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "--- PASS: TestCEGARSearch") {
		t.Fatalf("compiled search: %v\n%s", err, out)
	}
	t.Logf("compiled search:\n%s", out)
}
