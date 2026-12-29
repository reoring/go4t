// Run from the module root: go test -count=1 -v ./cmd/go4t/testdata/population/roles_test.go
package population

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/verify"
)

func roleSource(t *testing.T, path string) string {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(src)
}

func roleMutate(t *testing.T, path, before, after string) string {
	t.Helper()
	src := roleSource(t, path)
	if strings.Count(src, before) != 1 {
		t.Fatalf("cannot isolate %q in %s", before, path)
	}
	out := filepath.Join(t.TempDir(), filepath.Base(path))
	if err := os.WriteFile(out, []byte(strings.Replace(src, before, after, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	return out
}

func roleCheck(t *testing.T, bin, failure string, paths ...string) {
	t.Helper()
	// A mutation lives outside the checkout. The compiler requires every
	// entry file in a multi-file package to come from the same directory.
	if slices.ContainsFunc(paths[1:], func(path string) bool { return filepath.Dir(path) != filepath.Dir(paths[0]) }) {
		dir := t.TempDir()
		for i, path := range paths {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			paths[i] = filepath.Join(dir, filepath.Base(path))
			if err := os.WriteFile(paths[i], src, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	cmd := exec.Command(bin, append([]string{"check"}, paths...)...)
	data, err := cmd.CombinedOutput()
	text := string(data)
	if failure == "" {
		if err != nil || strings.Contains(text, "not proved") || strings.Contains(text, "no arguments satisfying") {
			t.Fatalf("check %v: %v\n%s", paths, err, text)
		}
		return
	}
	if err == nil || cmd.ProcessState.ExitCode() != 1 || strings.Count(text, ": law ") != 1 ||
		!strings.Contains(text, "law "+failure+": stuck normal forms differ") {
		t.Fatalf("want rejection of %s alone: %v\n%s", failure, err, text)
	}
	// Diagnostic search is bounded; a closed failing branch still isn't a
	// reachability claim. Check that separately by BFS and concrete replay.
	if !strings.Contains(text, "counterexample:") {
		if !strings.Contains(text, "LHS: false\nRHS: true") {
			t.Fatalf("unresolved %s, not a closed mismatch:\n%s", failure, text)
		}
		t.Logf("rejected %s (closed mismatch; no diagnostic witness)", failure)
		return
	}
	t.Logf("rejected %s with a diagnostic witness", failure)
}

// Both the checked and deliberately broken models run through the same
// exporter and BFS driver. Emission itself never counts as proof.
func roleBuild(t *testing.T, bin, writer, seal, left, right string) *driver.Module {
	t.Helper()
	m, err := driver.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	for _, pkg := range []struct{ name, source string }{
		{"writer", writer}, {"seal", seal}, {"left", left}, {"right", right},
	} {
		cmd := exec.Command(bin, "build", "--emit-go", filepath.Join(m.Dir, pkg.name), "--package", pkg.name, pkg.source)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("emit %s: %v\n%s", pkg.source, err, out)
		}
	}
	src := strings.TrimPrefix(roleSource(t, "roles/bfs.go"), "//go:build ignore\n\n")
	if err := m.Build(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestRoles(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "go4t")
	if out, err := exec.Command("go", "build", "-o", bin, "../..").CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, out)
	}
	const writer, laws = "writer/model.gt", "writer/roles.gt"
	const seal, direction = "roles/seal.gt", "roles/direction.gt"
	const left, right = "roles/left.gt", "roles/right.gt"
	roleCheck(t, bin, "", writer, laws)
	roleCheck(t, bin, "", seal)
	roleCheck(t, bin, "", direction, left, right)

	stale := roleMutate(t, writer, "RetryRelease => g", "RetryRelease => match a { Idle => g; Writer => g; Retired => false }")
	unlocked := roleMutate(t, seal, "!a && !g.multiple", "!a")
	high := roleMutate(t, direction, "Waiting => Ready", "Waiting => High")
	low := roleMutate(t, direction, "Waiting => Ready", "Waiting => Low")
	roleCheck(t, bin, "roleForeign", stale, laws)
	roleCheck(t, bin, "roleSealThird", unlocked)
	roleCheck(t, bin, "roleDirectedLeft", high, left, right)
	roleCheck(t, bin, "roleDirectedRight", low, left, right)
	// The wrong model actually passes if the endangered orientation is omitted.
	roleCheck(t, bin, "", high, right)
	roleCheck(t, bin, "", low, left)

	t.Run("premises", func(t *testing.T) {
		// Release must exclude a second writer; Acquire must know that any
		// existing writer holds busy. Neither fact follows from the other.
		noPair := roleMutate(t, laws, "requires roleTwo(g, a, b)\n{\n  roleLocal", "requires roleLocal(g, a) && roleLocal(g, b)\n{\n  roleLocal")
		roleCheck(t, bin, "roleForeign", writer, noPair)
		noLocal := roleMutate(t, laws, "requires roleTwo(g, a, b)\n{\n  rolePair(workerAfter", "requires roleLocal(g, a) && rolePair(a, b)\n{\n  rolePair(workerAfter")
		roleCheck(t, bin, "rolePairLeft", writer, noLocal)
	})
	t.Run("sharedAndFrame", func(t *testing.T) {
		const acquire = "Idle => true; Writer => g; Retired => g"
		ghost := roleMutate(t, writer, acquire, "Idle => true; Writer => g; Retired => true")
		roleCheck(t, bin, "roleShared", ghost, laws)
		orphan := roleMutate(t, writer, acquire, "Idle => g; Writer => g; Retired => g")
		roleCheck(t, bin, "roleOwn", orphan, laws)
		clobber := roleMutate(t, writer, "prepend(a, advance", "prepend(Writer, advance")
		roleCheck(t, bin, "roleThird", clobber, laws)
		falseStart := roleMutate(t, seal, "g{sealed: true}", "g{sealed: true, multiple: true}")
		roleCheck(t, bin, "roleSealShared", falseStart)
	})

	good := roleBuild(t, bin, writer, seal, direction, direction)
	bad := roleBuild(t, bin, stale, unlocked, high, low)
	for _, tc := range []struct {
		property string
		states   [3]uint64
		firstN   int
		oneActor string
		witness  string
	}{
		{"writerLocal", [3]uint64{3, 8, 20}, 2, "Acquire@0", "Acquire@0 Release@0 Acquire@1 RetryRelease@0"},
		{"writerPair", [3]uint64{3, 8, 20}, 3, "Acquire@0", "Acquire@0 Release@0 Acquire@1 RetryRelease@0 Acquire@2"},
		{"sealPair", [3]uint64{3, 7, 12}, 3, "Activate@0", "Activate@0 Activate@1 Seal@2"},
		{"directedLeft", [3]uint64{2, 4, 8}, 2, "Promote@0", "Promote@0"},
		{"directedRight", [3]uint64{2, 4, 8}, 2, "Promote@0", "Promote@1"},
	} {
		for n := 1; n <= 3; n++ {
			t.Run(fmt.Sprintf("%s/N=%d", tc.property, n), func(t *testing.T) {
				run := func(m *driver.Module, want verify.Verdict, replay ...string) verify.Report {
					t.Helper()
					args := append([]string{strconv.Itoa(n), tc.property}, replay...)
					r, err := m.Run(context.Background(), 5*time.Second, nil, args...)
					if err != nil || r.Verdict != want {
						t.Fatalf("%v: want %s, got %+v (%v)", args, want, r, err)
					}
					return r
				}
				if got := run(good, verify.Exhaustive).Checked; got != tc.states[n-1] {
					t.Fatalf("reachable states: %d, want %d", got, tc.states[n-1])
				}
				if n < tc.firstN {
					r := run(bad, verify.Exhaustive)
					// No violating path exists here. Replay a real state change
					// on both models, including in the singleton population.
					for _, m := range []*driver.Module{good, bad} {
						if run(m, verify.Tested, tc.oneActor).Checked != 2 {
							t.Fatalf("%s stuttered", tc.oneActor)
						}
					}
					t.Logf("mutant: %s, %d labeled states; replayed %s", r.Verdict, r.Checked, tc.oneActor)
					return
				}
				r := run(bad, verify.Counterexample)
				if !slices.Equal(r.Events, strings.Fields(tc.witness)) {
					t.Fatalf("shortest trace %v, want %s", r.Events, tc.witness)
				}
				if replay := run(bad, verify.Counterexample, r.Events...); !slices.Equal(replay.Events, r.Events) {
					t.Fatalf("replay diverged: %+v", replay)
				}
				run(good, verify.Tested, r.Events...)
				t.Logf("shortest: %v; replay violated mutant only", r.Events)
			})
		}
	}
}
