package abstraction

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

func compiler(t *testing.T) string {
	t.Helper()
	cli := filepath.Join(t.TempDir(), "go4t")
	if out, err := exec.Command("go", "build", "-o", cli, "../..").CombinedOutput(); err != nil {
		t.Fatalf("build go4t: %v\n%s", err, out)
	}
	return cli
}

// Build the experiments beside the actual emitted models, not Go copies of
// their transition functions. No generated source is written to the checkout.
func TestAbstraction(t *testing.T) {
	cli := compiler(t)
	dir := t.TempDir()
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	mod := "module go4trun\n\ngo 1.22\n\nrequire github.com/reoring/go4t v0.0.0\nreplace github.com/reoring/go4t => " + strconv.Quote(root) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0600); err != nil {
		t.Fatal(err)
	}
	for _, model := range []struct{ name, path string }{
		{"refinement", "../conformance/refinement"},
		{"finalizer", "../../../../controller/finalizer/model"},
	} {
		for _, args := range [][]string{
			{"check", model.path},
			{"build", "--emit-go", filepath.Join(dir, model.name), "--package", model.name, model.path},
		} {
			if out, err := exec.Command(cli, args...).CombinedOutput(); err != nil {
				t.Fatalf("go4t %v: %v\n%s", args, err, out)
			}
		}
	}
	files, err := filepath.Glob("lab/*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(file)), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("go", "test", "-count=1", "-v", ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	out, err := cmd.CombinedOutput()
	t.Logf("compiled lab:\n%s", out)
	if err != nil {
		t.Fatal(err)
	}
}
