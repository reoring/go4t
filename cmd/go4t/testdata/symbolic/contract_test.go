// Private development experiments for ADR 0053. No production package imports
// this package. All generated proofs are checked by the unmodified compiler.
package symbolic

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const (
	generationFile = "../abstraction/generation/model.gt"
	historyFile    = "../abstraction/cegar/model.gt"
	deliveryFile   = "../induction/delivery.gt"
)

var cli string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "go4t-symbolic-")
	if err != nil {
		panic(err)
	}
	cli = filepath.Join(dir, "go4t")
	build := exec.Command("go", "build", "-o", cli, "../..")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		os.RemoveAll(dir)
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func source(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// checkGT returns the actual diagnostics and exit status. Callers checking a
// negative control must identify the rejected law, not just any failure.
func checkGT(t *testing.T, text string) (string, int) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "model.gt")
	if err := os.WriteFile(file, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli, "check", file)
	// Solver-assisted discovery may use Z3, but these ordinary proofs must
	// also work in an isolated environment without an executable on PATH.
	cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(file))
	out, err := cmd.CombinedOutput()
	if err == nil {
		return string(out), 0
	}
	if e, ok := err.(*exec.ExitError); ok && e.ExitCode() == 1 {
		return string(out), 1
	}
	t.Fatalf("checker: %v: %s", err, out)
	return "", -1
}

// Common exchange format for the refined generation projection only. Bad is
// visible even in a coarse run. Open belongs only to the prior coarse view.
type block uint8

const (
	clearBlock block = iota
	freshBlock
	staleBlock
	deliveredBlock
	badBlock
	blockCount
)

var blockNames = [...]string{"Clear", "Fresh", "Stale", "Delivered", "Bad"}
var eventNames = [...]string{"Issue", "Revoke", "Advance", "Deliver"}

type relation [blockCount][len(eventNames)]uint8 // destination bit set

func (r relation) has(from block, e int, to block) bool {
	return r[from][e]&(1<<to) != 0
}

func (r *relation) add(from block, e int, to block) {
	r[from][e] |= 1 << to
}

// Explore all abstract successors, not just the first path to Bad. Nil means
// Bad is unreachable in this relation; safety still needs separate evidence.
func (r relation) closure() (reached []block, edges int, violation []string) {
	reached = []block{clearBlock}
	paths := map[block][]string{clearBlock: {}}
	for i := 0; i < len(reached); i++ {
		from := reached[i]
		for e, name := range eventNames {
			if r[from][e] == 0 || r[from][e] >= 1<<blockCount {
				panic(fmt.Sprintf("invalid row %s/%s", blockNames[from], name))
			}
			for to := range blockCount {
				if !r.has(from, e, to) {
					continue
				}
				edges++
				if _, seen := paths[to]; !seen {
					paths[to] = append(paths[from][:len(paths[from]):len(paths[from])], name)
					reached = append(reached, to)
				}
			}
		}
	}
	return reached, edges, paths[badBlock]
}
