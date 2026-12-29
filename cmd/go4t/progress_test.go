package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

func progressCLI(t *testing.T, dir string, want verify.Verdict, status int, args ...string) (verification.ProgressReport, string) {
	t.Helper()
	stdout, diag, code := toolsCommand(t, dir, "", append([]string{"explore"}, args...)...)
	var r verification.ProgressReport
	if err := json.Unmarshal([]byte(stdout), &r); err != nil || r.Verdict != want || code != status || !contract.ValidSHA256(r.Subject) {
		t.Fatalf("%v: expected %s/%d got exit %d (%v): %s %s", args, want, status, code, err, diag, stdout)
	}
	if (r.Witness != nil) != (want == verify.Counterexample) || (r.Witness != nil && !contract.ValidSHA256(r.TraceDigest)) {
		t.Fatalf("invalid witness: %s", stdout)
	}
	return r, stdout
}

func TestProgressFinalizer(t *testing.T) {
	dir := toolsModule(t)
	const root = "../../controller/finalizer/model"
	if err := os.Mkdir(filepath.Join(dir, "policy"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"lifecycle.gt", "policy/decision.gt", "cleanup.json"} {
		data, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			t.Fatal(err)
		}
		toolsWrite(t, filepath.Join(dir, file), string(data))
	}
	args := []string{"lifecycle.gt", "--progress", "Cleanup"}
	r, out := progressCLI(t, dir, verify.Counterexample, 1, append(args, "--suggest-fairness")...)
	s := r.Suggestion
	weak := []string{"Observe", "DeliverClose", "FinishClose"}
	if r.Checked != 748 || r.Transitions != 11220 || !r.Coverage.Trigger || !r.Coverage.FairExecution || !r.Coverage.FairContinuation || s == nil || !s.Minimal || s.Verdict != verify.Exhaustive || !slices.Equal(s.Fairness.Weak, weak) || !slices.Equal(s.Fairness.Strong, []string{"Submit"}) || len(s.Weakened) != 4 {
		t.Fatal(out)
	}
	t.Logf("%d states, %d transitions, %d queries; weak=%v strong=%v", r.Checked, r.Transitions, s.Queries, s.Fairness.Weak, s.Fairness.Strong)
	for _, w := range s.Weakened {
		if w.Action == "Submit" && w.To != "weak" || w.Action != "Submit" && w.To != "none" || len(w.Witness.Loop) == 0 {
			t.Fatalf("wrong weakening: %+v", w)
		}
		t.Logf("weaken %s to %s: %v", w.Action, w.To, w.Witness.Loop)
	}
	toolsWrite(t, filepath.Join(dir, "trace.json"), out)
	replayed, _ := progressCLI(t, dir, verify.Counterexample, 1, append(args, "--replay", "trace.json")...)
	if r.TraceDigest != replayed.TraceDigest || replayed.Coverage != nil {
		t.Fatal("replay must bind the same loop without claiming closure")
	}
	declared, report := progressCLI(t, dir, verify.Exhaustive, 0, append(args, "--fairness", "declared")...)
	if declared.Subject == r.Subject || !slices.Equal(declared.Fairness.Weak, weak) || !slices.Equal(declared.Fairness.Strong, []string{"Submit"}) {
		t.Fatal(report)
	}
	gated, evidence := progressCLI(t, dir, verify.Exhaustive, 1, ".", "--progress", "Cleanup", "--fairness", "declared", "--contract", "cleanup.json")
	if gated.Contract == nil || gated.Contract.Gate != contract.Blocked || len(gated.Contract.Dependencies) != 4 {
		t.Fatal(evidence)
	}
	file := filepath.Join(dir, "lifecycle.gt")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	toolsWrite(t, file, strings.Replace(string(data), "policy.Close => done{closing: true}", "policy.Close => done", 1))
	bad, evidence := progressCLI(t, dir, verify.Counterexample, 1, append(args, "--fairness", "declared", "--suggest-fairness")...)
	if bad.Checked != 232 || bad.Suggestion == nil || bad.Suggestion.Impossible == nil || bad.Suggestion.Reason != "UNAVOIDABLE_FAIR_LOOP" || bad.Suggestion.Verdict != verify.Counterexample {
		t.Fatal(evidence)
	}
	t.Logf("lost Close: %d states, loop %v", bad.Checked, bad.Suggestion.Impossible.Loop)
}

const progressGate = `package progress
//go4t:progress Drain
//go4t:when pending
//go4t:eventually finished
//go4t:allowed possible
//go4t:enabled enabled
//go4t:taken credited
//go4t:weak Deliver

type State = Waiting | Done deriving Eq, Debug
type Event = Deliver | Idle deriving Eq, Debug
func initial() State { Waiting }
func pending(s State) Bool { s == Waiting }
func finished(s State) Bool { s == Done }
func possible(s State, e Event) Bool { pending(s) }
func enabled(s State, e Event) Bool { pending(s) && e == Deliver }
func credited(s State, e Event, after State) Bool { e == Deliver && finished(after) }
func step(s State, e Event) State { if e == Deliver { Done } else { s } }
`

func TestProgressContracts(t *testing.T) {
	dir := toolsModule(t)
	file := toolsWrite(t, filepath.Join(dir, "gate.gt"), progressGate)
	const spec = `{"version":1,"target":"Drain","assumptions":[{"id":"delivery","event":"Deliver","statement":"Continuously pending work gets delivery opportunities.","evidence":{"test":"TestDrain","build":"gate-2","scope":"scheduler"}}]}`
	toolsWrite(t, filepath.Join(dir, "input.json"), spec)
	args := []string{"gate.gt", "--progress", "Drain", "--contract", "input.json"}
	before, original := progressCLI(t, dir, verify.Counterexample, 1, args...)
	if before.Contract == nil || before.Contract.Gate != contract.Blocked || !slices.Equal(before.Witness.Loop, []string{"Idle"}) {
		t.Fatal(original)
	}
	toolsWrite(t, filepath.Join(dir, "trace.json"), original)
	progressCLI(t, dir, verify.Counterexample, 1, append(args, "--replay", "trace.json")...)
	args = append(args, "--fairness", "declared")
	r, out := progressCLI(t, dir, verify.Exhaustive, 1, args...)
	if r.Contract == nil || r.Contract.Gate != contract.Blocked || r.Contract.Dependencies[0].Status != "OPEN" || r.Contract.SubjectSHA256 == before.Contract.SubjectSHA256 {
		t.Fatal(out)
	}
	receipt := contractReceipt(t, dir, r.Contract)
	args = append(args, "--receipt", receipt)
	ok, out := progressCLI(t, dir, verify.Exhaustive, 0, args...)
	if ok.Contract.Gate != contract.Ready || ok.Contract.Dependencies[0].Status != "SUPPORTED" {
		t.Fatal(out)
	}
	toolsWrite(t, file, strings.Replace(progressGate, "//go4t:weak", "//go4t:strong", 1))
	changed, out := progressCLI(t, dir, verify.Exhaustive, 1, args...)
	if changed.Contract.Dependencies[0].Status != "STALE" || changed.Contract.Gate != contract.Blocked {
		t.Fatal(out)
	}
	toolsWrite(t, filepath.Join(dir, "input.json"), strings.Replace(spec, `"event":"Deliver"`, `"event":"Idle"`, 1))
	unrelated, _ := progressCLI(t, dir, verify.Exhaustive, 1, args[:len(args)-2]...)
	other := contractReceipt(t, dir, unrelated.Contract)
	args[len(args)-1] = other
	uncovered, out := progressCLI(t, dir, verify.Exhaustive, 1, args...)
	if uncovered.Contract.Dependencies[0].Status != "SUPPORTED" || uncovered.Contract.Gate != contract.Blocked {
		t.Fatal(out)
	}
}

func TestProgressControls(t *testing.T) {
	dir := toolsModule(t)
	file := toolsWrite(t, filepath.Join(dir, "gate.gt"), progressGate)
	args := []string{"gate.gt", "--progress", "Drain"}
	r, out := progressCLI(t, dir, verify.Counterexample, 1, args...)
	if r.Witness.PendingFrom != 0 || r.Witness.Kind != "LIVELOCK" || r.Witness.Prefix == nil || len(r.Witness.Prefix) != 0 {
		t.Fatal(out)
	}
	trace := toolsWrite(t, filepath.Join(dir, "trace.json"), out)
	for _, bad := range []string{strings.Replace(out, `"pending_from":0`, `"pending_from":1`, 1), strings.Replace(out, `"loop":["Idle"]`, `"loop":["Deliver"]`, 1), strings.Replace(out, `"pending_from":0,`, "", 1)} {
		if bad == out {
			t.Fatal("missing expected evidence field")
		}
		toolsWrite(t, trace, bad)
		if stdout, _, code := toolsCommand(t, dir, "", "explore", "gate.gt", "--progress", "Drain", "--replay", trace); code == 0 || stdout != "" {
			t.Fatalf("tampering accepted: %s", stdout)
		}
	}
	toolsWrite(t, trace, out)
	for _, flag := range [][]string{{"--states", "1"}, {"--edges", "1"}, {"--depth", "0"}} {
		progressCLI(t, dir, verify.Bounded, 1, append(args, flag...)...)
	}
	for _, tc := range []struct {
		old, new string
		want     verify.Verdict
		reason   string
	}{
		{"initial() State { Waiting }", "initial() State { Done }", verify.Unknown, "UNREACHABLE_TRIGGER"},
		{"pending(s) && e == Deliver", "false", verify.Unsupported, ""},
		{"possible(s State, e Event) Bool { pending(s) }", "possible(s State, e Event) Bool { pending(s) && e == Deliver }", verify.Exhaustive, ""},
	} {
		toolsWrite(t, file, strings.Replace(progressGate, tc.old, tc.new, 1))
		exit := 1
		if tc.want == verify.Exhaustive {
			exit = 0
		}
		got, text := progressCLI(t, dir, tc.want, exit, args...)
		if tc.reason != "" && got.Reason != tc.reason {
			t.Fatal(text)
		}
	}
	progressCLI(t, dir, verify.Tested, 1, append(args, "--replay", trace)...)
	dead := strings.Replace(progressGate, "possible(s State, e Event) Bool { pending(s) }", "possible(s State, e Event) Bool { false }", 1)
	toolsWrite(t, file, strings.Replace(dead, "pending(s) && e == Deliver", "false", 1))
	d, text := progressCLI(t, dir, verify.Counterexample, 1, append(args, "--fairness", "declared")...)
	if d.Witness.Kind != "DEADLOCK" || !slices.Equal(d.Witness.Loop, []string{temporal.Terminal}) {
		t.Fatal(text)
	}
}

func TestProgressInvalidRecord(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "gate.gt"), strings.Replace(progressGate, "Waiting | Done", "{_: Bool}", 1))
	if out, diag, code := toolsCommand(t, dir, "", "explore", "gate.gt", "--progress", "Drain"); code == 0 || out != "" || !strings.Contains(diag, "expected identifier") {
		t.Fatalf("blank field is invalid syntax, not a valid finite state: %s %s", out, diag)
	}
}

func TestProgressFlags(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "gate.gt"), progressGate)
	for _, opts := range [][]string{{"--fairness", "none"}, {"--edges", "1"}, {"--suggest-fairness"}, {"--progress", "Drain", "--invariant", "safe"}, {"--progress", "Drain", "--population", "Workers", "--size", "2"}, {"--progress", "Drain", "--save-test", "progress_test.go"}, {"--progress", "Drain", "--fairness", "strong"}, {"--progress", "Drain", "--suggest-fairness", "--replay", "trace.json"}, {"--progress", "Drain", "--edges", "-1"}, {"--progress", "Drain", "--progress", "Drain"}} {
		if stdout, _, code := toolsCommand(t, dir, "", append([]string{"explore", "gate.gt"}, opts...)...); code == 0 || stdout != "" {
			t.Fatalf("accepted %v: %s", opts, stdout)
		}
	}
}
