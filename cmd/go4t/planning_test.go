package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/nativesynth"
	"github.com/reoring/go4t/internal/synth"
	"github.com/reoring/go4t/verify"
)

func accessSource(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "access", file))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSynthesisIndependentObligations(t *testing.T) {
	dir := toolsModule(t)
	policy := accessSource(t, "policy.gt")
	file := toolsWrite(t, filepath.Join(dir, "policy.gt"), policy)
	out, diag, status := toolsCommand(t, dir, "", "synth", file, "--plan", "auto")
	var evidence synth.Evidence
	if status != 0 || json.NewDecoder(strings.NewReader(diag)).Decode(&evidence) != nil || evidence.Plan == nil || evidence.Plan.Validated != 128 || len(evidence.Obligations) != 3 {
		t.Fatalf("synthesis: %d: %s", status, diag)
	}
	toolsWrite(t, filepath.Join(dir, "policy-checked.gt"), out)
	if stdout, stderr, status := toolsCommand(t, dir, "", "check", "policy-checked.gt"); status != 0 {
		t.Fatalf("stdout is not a checked program: %s%s", stdout, stderr)
	}
	const row = "publish: o.ready => Publish"
	for _, tc := range []struct{ replacement, reason string }{
		{"", "UNDERSPECIFIED"},
		{row + "\n    deny: o.ready => Wait", "CONFLICT"},
		{"publish: o.ready => Wait", "COUNTEREXAMPLE"},
	} {
		toolsWrite(t, file, strings.Replace(policy, row, tc.replacement, 1))
		stdout, stderr, status := toolsCommand(t, dir, "", "synth", file, "--plan", "auto", "-o", "policy-checked.gt")
		if status == 0 || stdout != "" || !strings.Contains(stderr, tc.reason) {
			t.Fatalf("expected %s; exit %d: %s%s", tc.reason, status, stdout, stderr)
		}
		if got, err := os.ReadFile(filepath.Join(dir, "policy-checked.gt")); err != nil || string(got) != out {
			t.Fatalf("failed %s overwrote last good output: %v", tc.reason, err)
		}
	}
	toolsWrite(t, file, policy)
	for _, args := range [][]string{{"synth", file, "--plan", "manual"}, {"controller", file, "--plan", "auto", "-o", "out"}} {
		if out, diag, status := toolsCommand(t, dir, "", args...); status == 0 || out != "" || !strings.Contains(diag, "plan") {
			t.Fatalf("unexpected option acceptance: %v: %s%s", args, out, diag)
		}
	}
}

const accessRelations = `
func permitted(o Seen, a Action) Bool {
  match a {
    Withdraw => o.revoked || o.fault || o.replaced
    Publish => o.ready && !o.revoked && !o.fault && !o.replaced
    Preserve => o.connected && !o.ready
    Wait => !o.connected && !o.ready
  }
}
func healthy(o Seen) Bool { !o.revoked && !o.fault && !o.replaced }
invariant allowed(o Seen) { permitted(o, decide(o)) }
invariant recovery(o Seen) requires healthy(o) {
  (decide(o{ready: false, connected: true}), decide(o{ready: false, connected: false}), decide(o{ready: true})) == (Preserve, Wait, Publish)
}
`

func TestSynthesisRelationalPublication(t *testing.T) {
	dir := toolsModule(t)
	policy := accessSource(t, "policy.gt") + accessRelations
	file := toolsWrite(t, filepath.Join(dir, "policy.gt"), policy)
	out, diag, status := toolsCommand(t, dir, "", "synth", file, "--plan", "auto", "-o", "checked.gt")
	if status != 0 {
		t.Fatalf("synth: %s%s", out, diag)
	}
	if out, diag, status := toolsCommand(t, dir, "", "check", "checked.gt"); status != 0 || strings.Contains(diag, "warning:") {
		t.Fatalf("check: %s%s", out, diag)
	}
	checked := filepath.Join(dir, "checked.gt")
	good, err := os.ReadFile(checked)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ from, to, claim, actual string }{
		{"Publish => o.ready", "Publish => !o.ready", "allowed", "false"},
		{"(Preserve, Wait, Publish)", "(Preserve, Publish, Publish)", "recovery", "(Preserve, Wait, Publish)"},
	} {
		toolsWrite(t, file, strings.Replace(policy, tc.from, tc.to, 1))
		out, diag, status := toolsCommand(t, dir, "", "synth", file, "--plan", "auto", "-o", "checked.gt")
		var evidence synth.Evidence
		if status == 0 || out != "" || json.NewDecoder(strings.NewReader(diag)).Decode(&evidence) != nil || len(evidence.Obligations) == 0 {
			t.Fatalf("expected rejection of %s: %s%s", tc.claim, out, diag)
		}
		last := evidence.Obligations[len(evidence.Obligations)-1]
		if last.Name != tc.claim || last.Status != "COUNTEREXAMPLE" || last.Actual != tc.actual || len(last.Input) != 7 {
			t.Fatalf("missing confirmed violation: %s", diag)
		}
		if got, err := os.ReadFile(checked); err != nil || string(got) != string(good) {
			t.Fatalf("failed %s replaced checked source: %v", tc.claim, err)
		}
	}
}

func TestNativeAutomaticPlan(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "decision.go"), accessSource(t, "decision.go"))
	policy := accessSource(t, "policy.gt") + accessRelations + `
//go4t:yield Withdraw = withdraw
//go4t:yield Publish = publish
//go4t:yield Preserve = preserve
//go4t:yield Wait = wait
`
	run := func(source, dest string, want verify.Verdict) nativesynth.Report {
		t.Helper()
		toolsWrite(t, filepath.Join(dir, "policy.gt"), source)
		out, diag, status := toolsCommand(t, dir, "", "synth", "policy.gt", "--plan", "auto", "--against", ".", "--func", "decide", "--emit-go", dest)
		var r nativesynth.Report
		if err := json.Unmarshal([]byte(out), &r); err != nil || r.Verdict != want || (status == 0) != want.Success() {
			t.Fatalf("want %s, exit %d: %s%s", want, status, out, diag)
		}
		if !want.Success() {
			if _, err := os.Lstat(filepath.Join(dir, dest)); !os.IsNotExist(err) {
				t.Fatal("published a failed comparison")
			}
		}
		return r
	}
	r := run(policy, "review", verify.Exhaustive)
	if len(r.Stages) != 1 || r.Raw == nil || r.Raw.Checked != 128 || r.Stages[0].Core == nil || r.Stages[0].Core.Checked != 128 || len(r.Obligations) != 5 {
		t.Fatalf("missing original inputs or checks: %+v", r)
	}
	plan := r.Stages[0].Plan
	if plan == nil || plan.Validated != 128 || plan.Shape != "cut" || !slices.Equal(plan.Unused, []string{"retry", "logged"}) {
		t.Fatalf("failed to isolate the shared guard: %+v", plan)
	}
	for i, n := range []int{64, 8, 4, 128, 16} {
		if o := r.Obligations[i]; o.Premises != n || o.Examined < 1 || o.Examined > n || o.Status != "PROVED" || o.Proof != "generated" {
			t.Fatalf("claim %d: %+v", i, o)
		}
	}
	wrong := strings.Replace(policy, "publish: o.ready => Publish", "publish: o.ready => Wait", 1)
	bad := run(wrong, "bad", verify.Counterexample)
	if bad.Phase != "obligations" || bad.Raw != nil || len(bad.Obligations) < 2 || !bad.Obligations[1].Input["ready"] || bad.Obligations[1].Actual != "Wait" {
		t.Fatalf("missing positive obligation witness: %+v", bad)
	}
	swapped := strings.NewReplacer("Publish = publish", "Publish = wait", "Wait = wait", "Wait = publish")
	bad = run(swapped.Replace(policy), "wrong-yield", verify.Counterexample)
	if bad.Phase != "raw" || bad.Raw == nil {
		t.Fatalf("expected a raw difference not a proof failure: %+v", bad)
	}
}
