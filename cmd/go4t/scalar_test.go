package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const maximumInput = `package extrema
synth func maximum(a Int, b Int) Int
law commutative(x Int, y Int) { maximum(x,y) == maximum(y,x) }
law upper(x Int, y Int) { maximum(x,y) >= x }
law member(x Int, y Int) { (maximum(x,y) == x) || (maximum(x,y) == y) }`

func TestScalarOptions(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	toolsWrite(t, filepath.Join(dir, "input.gt"), maximumInput)
	for _, flags := range [][]string{
		{"--bundle", "out", "-o", "candidate.gt"}, {"--bundle", "out", "--plan", "auto"},
		{"--bundle", "out", "--against", "."}, {"--bundle", "out", "--emit-go", "review"},
		{"--bundle", "out", "--check-bundle", "out"}, {"--check-bundle", "out", "--depth", "1"},
		{"--check-bundle", "out", "--limit", "10"}, {"--depth", "2"}, {"--bundle", ""},
		{"--bundle", "out", "--bundle", "review"}, {"--bundle", "out", "--depth", "4"},
		{"--bundle", "out", "--depth", "0", "--depth", "1"},
	} {
		args := append([]string{"synth", "input.gt"}, flags...)
		out, diag, code := toolsCommand(t, dir, "", args...)
		if code == 0 || out != "" || diag == "" || strings.Contains(diag, "UNKNOWN") {
			t.Errorf("%v: status=%d stdout=%q diagnostics=%q", args, code, out, diag)
		}
	}
	if out, diag, code := toolsCommand(t, dir, "", "synth", "input.gt", "--bundle", "out"); code == 0 || out != "" || !strings.Contains(diag, "UNKNOWN") {
		t.Fatalf("missing Z3: %d: %s %s", code, out, diag)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 || files[0].Name() != "input.gt" {
		t.Fatalf("partial output from failed request: %v %v", files, err)
	}
}

func TestScalarBundleInConsumerModule(t *testing.T) {
	if _, err := exec.LookPath("z3"); err != nil {
		t.Skip("requires z3")
	}
	producer := t.TempDir()
	file := toolsWrite(t, filepath.Join(producer, "maximum.gt"), maximumInput)
	src := filepath.Join(producer, "result")
	if out, diag, code := toolsCommand(t, producer, "", "synth", file, "--bundle", src, "--depth", "1"); code != 0 || out != "" || !strings.Contains(diag, "SYNTHESIZED") {
		t.Fatalf("publish: %d: %s %s", code, out, diag)
	}
	if out, diag, code := toolsCommand(t, producer, "", "synth", file, "--bundle", src); code == 0 || out != "" || !strings.Contains(diag, "refusing") {
		t.Fatalf("existing destination: %d: %s %s", code, out, diag)
	}
	if out, diag, code := toolsCommand(t, producer, "", "synth", file, "--bundle", "shallow", "--depth", "0"); code == 0 || out != "" || !strings.Contains(diag, "BOUNDED") {
		t.Fatalf("depth: %d: %s %s", code, out, diag)
	}
	if _, err := os.Stat(filepath.Join(producer, "shallow")); !os.IsNotExist(err) {
		t.Fatal("published bounded search")
	}
	consumer := toolsModule(t)
	dest := filepath.Join(consumer, "review")
	if err := os.Rename(src, dest); err != nil {
		t.Fatal(err)
	}
	toolsWrite(t, filepath.Join(consumer, "renamed.gt"), maximumInput)
	before, err := readScalarFiles(dest, "maximum")
	if err != nil {
		t.Fatal(err)
	}
	out, diag, code := toolsCommand(t, consumer, "", "synth", "--check-bundle", "review", "renamed.gt")
	var got struct {
		Version                  int `json:"version"`
		Profile, Outcome, Target string
		Checks                   []struct{ Kind, Verdict string }
	}
	if code != 0 || diag != "" || json.Unmarshal([]byte(out), &got) != nil || got.Version != 2 || got.Outcome != "RECHECKED" || got.Profile != "scalar" || got.Target != "maximum" {
		t.Fatalf("recheck: %d: %s %s", code, out, diag)
	}
	var checks int
	for _, claim := range got.Checks {
		if claim.Verdict != "PROVED" {
			t.Fatalf("unchecked claim: %+v", claim)
		}
		if claim.Kind != "source-proof" {
			checks++
		}
	}
	// Independently replay this known, freshly generated fixture only. The
	// recheck command itself must never send saved text to the solver.
	replay, err := exec.Command("z3", filepath.Join(dest, "evidence.smt2")).CombinedOutput()
	if err != nil || checks == 0 || string(replay) != strings.Repeat("unsat\n", checks) {
		t.Fatalf("%d claims: %s %v", checks, replay, err)
	}
	for _, args := range [][]string{{"check", "review/source"}, {"build", "--emit-go", "policy", "--package", "policy", "review/source"}} {
		if stdout, stderr, code := toolsCommand(t, consumer, "", args...); code != 0 {
			t.Fatalf("%v: %d: %s %s", args, code, stdout, stderr)
		}
	}
	toolsWrite(t, filepath.Join(consumer, "policy", "consumer_test.go"), `package policy_test
import ("testing"; "clitoolstest/policy"; "math")
func TestMaximum(t *testing.T) {
 for _, x := range []int64{math.MinInt64,-1,0,1,math.MaxInt64} {
  for _, y := range []int64{math.MinInt64,-1,0,1,math.MaxInt64} {
   if got := policy.Maximum(x,y); got != max(x,y) { t.Fatalf("maximum(%d,%d)=%d",x,y,got) }
  }
 }
}`)
	cmd := exec.Command("go", "test", "-count=1", "./policy")
	cmd.Dir = consumer
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("consumer: %v: %s", err, data)
	}
	after, err := readScalarFiles(dest, "maximum")
	if err != nil || !bytes.Equal(before.Report, after.Report) || !bytes.Equal(before.Source, after.Source) || !bytes.Equal(before.IR, after.IR) || !bytes.Equal(before.Spec, after.Spec) || !bytes.Equal(before.Evidence, after.Evidence) {
		t.Fatalf("recheck modified the bundle: %v", err)
	}
	toolsWrite(t, filepath.Join(consumer, "renamed.gt"), maximumInput+"\n")
	if out, diag, code := toolsCommand(t, consumer, "", "synth", "renamed.gt", "--check-bundle", "review"); code == 0 || out != "" || !strings.Contains(diag, "input digest") {
		t.Fatalf("different input: %d: %s %s", code, out, diag)
	}
}
