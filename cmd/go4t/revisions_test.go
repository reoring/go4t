package main

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/reoring/go4t/verify"
)

func TestRevisionComparison(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		c.Dir = dir
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	toolsWrite(t, filepath.Join(dir, "go.mod"), "module revisiontrial\n\ngo 1.22\n")
	path := filepath.Join(dir, "policy.go")
	const src = `package policy
 type facts struct { grant, ready bool }
 func decide(f facts) bool { return f.grant && f.ready }
 func positive(n int64) bool { return n > 0 }
 `
	toolsWrite(t, path, src)
	git("add", ".")
	git("commit", "-qm", "before")
	base := git("rev-parse", "HEAD")
	good := strings.NewReplacer("f.grant && f.ready", "f.ready && f.grant", "n > 0", "0 < n").Replace(src)
	toolsWrite(t, path, good)
	git("commit", "-qam", "after")
	toolsWrite(t, path, strings.NewReplacer("f.ready && f.grant", "f.ready", "0 < n", "0 <= n").Replace(good))
	args := []string{"verify", "--base", base, "--func", "decide", "--engine", "finite"}
	if r := verificationCommand(t, dir, verify.Exhaustive, append(args, "--head", "HEAD")...); r.Checked != 4 {
		t.Fatal(r)
	}
	if r := verificationCommand(t, dir, verify.Counterexample, args...); r.Want != false || r.Got != true {
		t.Fatal(r)
	}
	out, stderr, exit := toolsCommand(t, dir, "", "verify", "--base", "HEAD", "--ints", "-1:1")
	if exit != 1 || strings.Count(out, "COUNTEREXAMPLE") != 2 {
		t.Fatalf("expected both differences: %s %s", out, stderr)
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		var r revisionReport
		if err := json.Unmarshal([]byte(line), &r); err != nil || r.Function == "" {
			t.Fatalf("%s: %v", line, err)
		}
	}
	if _, err := exec.LookPath("z3"); err == nil {
		verificationCommand(t, dir, verify.Proved, "verify", "--base", base, "--head", "HEAD", "--func", "positive")
		verificationCommand(t, dir, verify.Counterexample, "verify", "--base", "HEAD", "--func", "positive")
	}
	if _, _, code := toolsCommand(t, dir, "", "verify", "--base", "HEAD", "--head", "HEAD"); code == 0 {
		t.Fatal("empty comparison passed")
	}
}

func TestVerificationPrivateFields(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "old.go"), `package policy
type inner struct { ok bool }
type observation struct { active bool; leaf inner }
func admit(o observation) bool {return o.active && o.leaf.ok}
`)
	if _, stderr, code := toolsCommand(t, dir, "", "extract", ".", "--func", "admit", "-o", "original.gt"); code != 0 {
		t.Fatal(stderr)
	}
	r := verificationCommand(t, dir, verify.Exhaustive, "verify", "--func", "admit", "--against", ".", "original.gt")
	if r.Checked != 4 {
		t.Fatal(r)
	}
}
