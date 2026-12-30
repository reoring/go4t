package abstraction

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/driver"
)

func TestGeneration(t *testing.T) {
	cli := compiler(t)
	const model = "generation/model.gt"
	if out, err := exec.Command(cli, "check", model).CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("go4t check %s: %v\n%s", model, err, out)
	}
	t.Log("6 laws checked: 3 history equations plus initialIncluded, stepIncluded, safetyReflected; symbolic Int pairs, both views and implementations")

	// Try making Advance deterministic: Fresh expires and Stale stays stale.
	// The compressed prefix puts the request one tick ahead for every g, so
	// the diagnostic need not guess a rare pair of independently chosen Ints.
	const negative = `
func _increment(a Block) Block { if a == Fresh { Stale } else { a } }

law deterministicIncrement(g Int) {
  _increment(project(waiting(g, -1), true)) == project(step(waiting(g, -1), Advance, false), true)
}
`
	src, err := os.ReadFile(model)
	if err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(t.TempDir(), "deterministic.gt")
	if err := driver.WriteNew(bad, append(src, negative...)); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(cli, "check", bad).CombinedOutput()
	exit, ok := err.(*exec.ExitError)
	text := string(out)
	if !ok || exit.ExitCode() != 1 || strings.Count(text, ": law ") != 1 ||
		!strings.Contains(text, "law deterministicIncrement: stuck normal forms differ") ||
		!strings.Contains(text, "counterexample: g = ") || !strings.Contains(text, "LHS: Stale\n  RHS: Fresh") {
		t.Fatalf("want a concrete refutation of deterministicIncrement alone: %v\n%s", err, text)
	}
	t.Logf("go4t check rejected deterministic Advance:\n%s", text)

	mod, err := driver.PrepareBuildModule("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mod.Close)
	if out, err := exec.Command(cli, "build", "--emit-go", filepath.Join(mod.Dir, "model"), "--package", "model", model).CombinedOutput(); err != nil {
		t.Fatalf("emit %s: %v\n%s", model, err, out)
	}
	search, err := os.ReadFile("generation/search_test.go")
	if err != nil {
		t.Fatal(err)
	}
	if err := driver.WriteNew(filepath.Join(mod.Dir, "search_test.go"), search); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-count=1", "-v", ".")
	cmd.Dir = mod.Dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	out, err = cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "--- PASS: TestGenerationSearch") || !strings.Contains(string(out), "--- PASS: TestGenerationExactness") {
		t.Fatalf("compiled search: %v\n%s", err, out)
	}
	t.Logf("compiled search:\n%s", out)
}
