package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/nativesynth"
	"github.com/reoring/go4t/verify"
)

const nativeRules = `package policy
//go4t:fact choose.failed = x.failure != ""
//go4t:yield Fail = plan{publish: false, reason: x.failure}
//go4t:yield Wait = plan{publish: false, reason: "waiting"}
//go4t:yield Publish = plan{publish: true, reason: ""}

type Facts = { failed: Bool, waiting: Bool }
type Action = Fail | Wait | Publish
synth func choose(o Facts) Action
law failed(o Facts) requires o.failed { choose(o) == Fail }
law waiting(o Facts) requires !o.failed && o.waiting { choose(o) == Wait }
law ready(o Facts) requires !o.failed && !o.waiting { choose(o) == Publish }
`

func nativeFixture(t *testing.T) string {
	t.Helper()
	dir := toolsModule(t)
	if err := os.Mkdir(filepath.Join(dir, "preview"), 0o755); err != nil {
		t.Fatal(err)
	}
	toolsWrite(t, filepath.Join(dir, "preview", "types.go"), `package preview
type reason string
type observation struct { waiting bool; failure reason }
type plan struct { publish bool; reason reason }
`)
	toolsWrite(t, filepath.Join(dir, "preview", "original.go"), `package preview
func decide(o observation) plan {
 if o.failure!="" { return plan{reason:o.failure} }
 if o.waiting { return plan{reason:"waiting"} }
 return plan{publish:true}
}`)
	toolsWrite(t, filepath.Join(dir, "domain.json"), `{"x.failure":["","offline","other"]}`)
	toolsWrite(t, filepath.Join(dir, "rules.gt"), nativeRules)
	return dir
}

func runNativeTest(t *testing.T, dir, source, dest string, want verify.Verdict, extra ...string) nativesynth.Report {
	t.Helper()
	args := []string{"synth", source, "--against", "./preview", "--func", "decide", "--domain", "domain.json", "--emit-go", dest}
	out, diag, code := toolsCommand(t, dir, "", append(args, extra...)...)
	var report nativesynth.Report
	if err := json.Unmarshal([]byte(out), &report); err != nil || report.Verdict != want || (code == 0) != want.Success() {
		t.Fatalf("%v: expected %s; exit %d: %s\n%s", args, want, code, out, diag)
	}
	path := filepath.Join(dir, dest)
	if !want.Success() {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("published after failure: %v", err)
		}
		return report
	}
	data, err := os.ReadFile(filepath.Join(path, "evidence.json"))
	if err != nil || string(data) != out {
		t.Fatalf("evidence disagrees with stdout: %v", err)
	}
	if len(report.Digests) != 1+len(report.Stages) || report.Reference == "" || report.Raw == nil || report.Raw.Checked != report.Domain.Expected {
		t.Fatalf("incomplete evidence: %s", out)
	}
	for name, digest := range report.Digests {
		data, err := os.ReadFile(filepath.Join(path, name))
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
			t.Fatalf("invalid digest: %s %v", name, err)
		}
		if filepath.Ext(name) == ".gt" {
			if _, err, code := toolsCommand(t, dir, "", "check", filepath.Join(dest, name)); code != 0 {
				t.Fatalf("checked stage %s: %s", name, err)
			}
		}
	}
	return report
}

func TestNativeSynthesis(t *testing.T) {
	dir := nativeFixture(t)
	r := runNativeTest(t, dir, "rules.gt", "review", verify.Exhaustive)
	if r.Raw.Checked != 6 || len(r.Stages) != 1 || r.Stages[0].Core.Checked != 4 || *r.Stages[0].Uncovered != 0 {
		t.Fatal(r)
	}
	// Use the published bytes in a module with no go4t dependency. Every
	// path, including a dynamic failure reason, must stay on the stack.
	consumer := t.TempDir()
	toolsWrite(t, filepath.Join(consumer, "go.mod"), "module consumer\n\ngo 1.22\n")
	for _, path := range []string{"preview/types.go", "review/candidate.go"} {
		data, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil {
			t.Fatal(err)
		}
		toolsWrite(t, filepath.Join(consumer, filepath.Base(path)), string(data))
	}
	toolsWrite(t, filepath.Join(consumer, "decision_test.go"), `package preview
import "testing"
var result plan
func TestNative(t *testing.T){
 for _,c:=range []struct{in observation; want plan}{
  {observation{false,""},plan{true,""}}, {observation{true,""},plan{false,"waiting"}},
  {observation{false,"arbitrary"},plan{false,"arbitrary"}}, {observation{true,"payload"},plan{false,"payload"}},
 } {
  allocs:=testing.AllocsPerRun(1000,func(){result=decide(c.in)})
  if result!=c.want||allocs!=0 {t.Fatalf("%+v: %+v, %v allocs",c.in,result,allocs)}
 }
}`)
	cmd := exec.Command("go", "test", "-mod=readonly", ".")
	cmd.Dir = consumer
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("consumer: %v\n%s", err, data)
	}
	if _, _, code := toolsCommand(t, dir, "", "synth", "rules.gt", "--against", "preview", "--func", "decide", "--emit-go", "review", "--domain", "domain.json"); code == 0 {
		t.Fatal("overwrote review")
	}
}

func TestNativeRejectsIncorrectResults(t *testing.T) {
	dir := nativeFixture(t)
	for _, tc := range []struct{ name, from, to string }{
		{"payload", "reason: x.failure", `reason: "lost"`},
		{"projection", `x.failure != ""`, "x.waiting"},
		{"result", "publish: true", "publish: false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			toolsWrite(t, filepath.Join(dir, "rules.gt"), strings.Replace(nativeRules, tc.from, tc.to, 1))
			r := runNativeTest(t, dir, "rules.gt", tc.name, verify.Counterexample)
			if r.Phase != "raw" || r.Stages[0].Core.Verdict != verify.Exhaustive || r.Raw == nil || len(r.Raw.Inputs) == 0 || r.Raw.Want == nil || r.Raw.Got == nil || len(r.Raw.Facts) != 1 {
				t.Fatalf("missing witness: %+v", r)
			}
		})
	}
}

func TestNativeRejectsInvalidRequests(t *testing.T) {
	dir := nativeFixture(t)
	for _, args := range [][]string{{"synth", "rules.gt"}, {"synth", "rules.gt", "--against", "preview"}, {"synth", "rules.gt", "-o", "out", "--emit-go", "review", "--func", "decide", "--against", "preview"}} {
		if _, _, code := toolsCommand(t, dir, "", args...); code == 0 {
			t.Fatalf("accepted %v", args)
		}
	}
	runNativeTest(t, dir, "rules.gt", "bounded", verify.Bounded, "--limit", "5")
	toolsWrite(t, filepath.Join(dir, "rules.gt"), strings.Replace(nativeRules, "law ready", "//law ready", 1))
	r := runNativeTest(t, dir, "rules.gt", "gap", verify.Unknown)
	if r.Synthesis != "UNDERSPECIFIED" || r.Phase != "synthesis" {
		t.Fatal(r)
	}
}

func TestNativeRetirement(t *testing.T) {
	dir := toolsModule(t)
	if err := os.Mkdir(filepath.Join(dir, "preview"), 0o755); err != nil {
		t.Fatal(err)
	}
	var rules string
	for _, name := range []string{"decision.go", "domain.json", "retirement.gt", "eligibility.gt", "contract.json"} {
		b, err := os.ReadFile(filepath.Join("testdata", "retirement", name))
		if err != nil {
			t.Fatal(err)
		}
		if name == "retirement.gt" {
			rules = string(b)
		}
		if name == "decision.go" {
			name = filepath.Join("preview", name)
		}
		toolsWrite(t, filepath.Join(dir, name), string(b))
	}
	r := runNativeTest(t, dir, "retirement.gt", "review", verify.Exhaustive)
	if r.Raw.Checked != 1152 || len(r.Stages) != 2 || r.Stages[0].Core.Checked != 4 || r.Stages[1].Core.Checked != 512 || *r.Stages[1].Uncovered == 0 {
		t.Fatalf("wrong scope: %+v", r)
	}
	verified := runNativeTest(t, dir, "retirement.gt", "checked", verify.Exhaustive, "--contract", "contract.json")
	if verified.Contract == nil || verified.Contract.Gate != "READY" || len(verified.Contract.Projection) != 3 || verified.Raw.Checked != r.Raw.Checked || verified.Digests["candidate.go"] != r.Digests["candidate.go"] {
		t.Fatalf("contract changed the candidate or comparison: %+v", verified)
	}
	for _, pr := range verified.Contract.Projection {
		if pr.Checked != 1152 || pr.Verdict != verify.Exhaustive || pr.True == 0 || pr.False == 0 || pr.True+pr.False != pr.Checked {
			t.Fatalf("incomplete projection: %+v", pr)
		}
	}
	// Another consumer may intentionally rearm an identical revision. It
	// needs a different policy; no first-match exception can hide the change.
	bad := strings.Replace(rules, "o.hasHead && o.sameHead => Retired", "o.hasHead && o.sameHead => Rearm", 1)
	toolsWrite(t, filepath.Join(dir, "changed.gt"), bad)
	failed := runNativeTest(t, dir, "changed.gt", "rearm", verify.Counterexample)
	if failed.Phase != "raw" || len(failed.Raw.Facts) != 2 {
		t.Fatalf("lost stage trace: %+v", failed)
	}
}
