// Run from the module root: go test -count=1 -v ./cmd/go4t/testdata/composition
package composition

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/internal/induction"
	"github.com/reoring/go4t/verify"
	engine "github.com/reoring/go4t/verify/induction"
)

func mutate(t *testing.T, model, old, replacement string) string {
	t.Helper()
	data, err := os.ReadFile(model)
	if err != nil || strings.Count(string(data), old) != 1 {
		t.Fatalf("cannot isolate %q in %s: %v", old, model, err)
	}
	path := filepath.Join(t.TempDir(), filepath.Base(model))
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), old, replacement, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPlans(t *testing.T) {
	grant := []part{{"sourceSafe", nil}, {"grantSafe", nil}, {"safe", []string{"sourceSafe"}}}
	relay := []part{{"safeA", []string{"safeB"}}, {"safeB", []string{"safeA"}}}
	delivery := []part{{"regionA", nil}, {"regionB", nil}, {"regionC", nil}}
	for _, tc := range []struct {
		name, model string
		plan        []part
		failure     string
	}{
		{"grant", "grant.gt", grant, ""},
		{"stale", stale(t), grant, "keep_safe"},
		{"blindMonitor", mutate(t, stale(t), "s.violation || (opening && !(s.unused || s.cleaned))", "s.violation"), grant, "effectGoal"},
		{"noProvider", "grant.gt", grant[1:], "undischarged: sourceSafe"},
		{"mutual", "relay.gt", relay, ""},
		{"noPeerFact", "relay.gt", []part{{"safeA", nil}, relay[1]}, "keep_safeA"},
		{"badBase", mutate(t, "relay.gt", "State(false, false, false, false)", "State(false, true, false, false)"), relay, "base_safeA"},
		{"split", "delivery.gt", delivery, ""},
		{"interference", crossWrite(t), delivery, "keep_regionB"},
		{"missingLane", "delivery.gt", delivery[:2], "BOUNDED: systemGoal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := split(t, tc.model, tc.plan); got != tc.failure {
				t.Fatalf("failed obligation %q, want %q", got, tc.failure)
			}
		})
	}
}

func stale(t *testing.T) string {
	return mutate(t, "grant.gt", "s.cachedDone && s.done", "s.cachedDone")
}

func crossWrite(t *testing.T) string {
	return mutate(t, "delivery.gt", "invalidatedA: s.pendingA, visibleA: false}", "invalidatedA: s.pendingA, visibleA: false, invalidatedB: false}")
}

// Restrict candidate generation only; selection and proof see all 12 fields
// and events. The three ownership groups are explicit experimental inputs.
func TestProjection(t *testing.T) {
	data, err := os.ReadFile("delivery.gt")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"delivery.gt": data}
	sys, err := induction.Load(files, "safe", nil, "composition-poc")
	if err != nil {
		t.Fatal(err)
	}
	var pool []engine.Candidate
	var want []string
	for _, suffix := range []string{"A", "B", "C"} {
		fields := []string{"closed" + suffix, "pending" + suffix, "invalidated" + suffix, "visible" + suffix}
		local, err := engine.Pool(nil, fields, true)
		if err != nil {
			t.Fatal(err)
		}
		pool = append(pool, local...)
		want = append(want, fmt.Sprintf("closed%s && pending%s => invalidated%s", suffix, suffix, suffix))
	}
	obs, err := induction.Observe(context.Background(), sys, pool, induction.Limits{Pairs: engine.MaxPairs, States: 100000, Timeout: 30 * time.Second})
	if err != nil || obs.Problem != "" || obs.Bound != "" || !slices.Equal(obs.Kept, want) {
		t.Fatalf("projection: %v problem=%q bound=%q kept=%v", err, obs.Problem, obs.Bound, obs.Kept)
	}
	var selected []engine.Candidate
	for _, c := range pool {
		if slices.Contains(obs.Kept, c.ID) {
			selected = append(selected, c)
		}
	}
	p := induction.Certify(sys, selected, "joint-probe")
	t.Logf("pool=%d kept=%v rounds=%d pairs=%d joint proof=%s/%s/%s branches=%d reason=%s", len(pool), obs.Kept, obs.Rounds, obs.Pairs, p.Base, p.Preservation, p.Consequence, p.Branches, p.Reason)
	if p.Complete() {
		files[sys.ProofFile] = p.Source
		if _, err := induction.Load(files, "safe", nil, "composition-poc"); err != nil {
			t.Fatal(err)
		}
	} else if p.Preservation != "BOUNDED" && p.Consequence != "BOUNDED" {
		t.Fatal("unexpected joint proof failure")
	}

	// Feed the discovered expressions, not the hand-authored regionX
	// predicates, into the split proof on the same initial state and step.
	var derived strings.Builder
	derived.Write(data)
	var plan []part
	for i, suffix := range []string{"A", "B", "C"} {
		name := "discovered" + suffix
		fmt.Fprintf(&derived, "\nfunc %s(s State) Bool { safe%s(s) && %s }\n", name, suffix, selected[i].Expression("s"))
		plan = append(plan, part{name, nil})
	}
	model := filepath.Join(t.TempDir(), "discovered.gt")
	if err := os.WriteFile(model, []byte(derived.String()), 0600); err != nil {
		t.Fatal(err)
	}
	if failure := split(t, model, plan); failure != "" {
		t.Fatalf("discovered composition failed at %s", failure)
	}
}

func TestCLI(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "go4t")
	if out, err := exec.Command("go", "build", "-o", bin, "../..").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	run := func(success bool, args ...string) []byte {
		t.Helper()
		cmd := exec.Command(bin, args...)
		var diag strings.Builder
		cmd.Stderr = &diag
		out, err := cmd.Output()
		if (err == nil) != success || (!success && cmd.ProcessState.ExitCode() != 1) {
			t.Fatalf("%v: %v %s %s", args, err, diag.String(), out)
		}
		return out
	}
	verifyRun := func(want verify.Verdict, args ...string) verify.Report {
		t.Helper()
		out := run(want.Success(), args...)
		var r verify.Report
		if err := json.Unmarshal(out, &r); err != nil || r.Verdict != want {
			t.Fatalf("%v: want %s: %v %s", args, want, err, out)
		}
		t.Logf("%v: %s checked=%d events=%v %s", args, r.Verdict, r.Checked, r.Events, r.Reason)
		return r
	}
	prove := func(file, target string, flags ...string) {
		t.Helper()
		bundle := filepath.Join(t.TempDir(), "proof")
		verifyRun(verify.Proved, append([]string{"prove", file, "--invariant", target, "--emit-proof", bundle}, flags...)...)
		run(true, "check", bundle)
	}
	for _, model := range []string{"grant.gt", "delivery.gt", "relay.gt"} {
		out := string(run(true, "test", model))
		if !strings.Contains(out, "PASS test") {
			t.Fatalf("%s: no successful examples: %s", model, out)
		}
		t.Log(out)
		r := verifyRun(verify.Exhaustive, "explore", model)
		if model == "delivery.gt" && r.Checked != 216 {
			t.Fatalf("unexpected product: %d", r.Checked)
		}
	}
	prove("grant.gt", "safe", "--candidate", "sourceSafe")
	// A resource bound is a measurement of the monolithic baseline, not
	// evidence for or against the split certificate above.
	if r := verifyRun(verify.Bounded, "prove", "grant.gt", "--invariant", "region"); !strings.Contains(r.Reason, "step limit") {
		t.Fatal(r)
	}
	prove("relay.gt", "safe")
	if r := verifyRun(verify.Unknown, "prove", "relay.gt", "--invariant", "safeA"); r.Reason != "NOT_INDUCTIVE" {
		t.Fatal(r)
	}
	if r := verifyRun(verify.Bounded, "prove", "delivery.gt", "--strengthen", "auto"); !strings.Contains(r.Reason, "candidate limit") {
		t.Fatal(r)
	}
	broken := stale(t)
	if r := verifyRun(verify.Counterexample, "prove", broken, "--candidate", "sourceSafe"); !slices.Equal(r.Events, []string{"ConfirmCleanup", "Recheck", "Observe", "LoseEvidence", "Regrant"}) {
		t.Fatal(r)
	}
	prove(broken, "sourceSafe")
	prove(broken, "grantSafe")
	cross := crossWrite(t)
	if r := verifyRun(verify.Counterexample, "explore", cross, "--invariant", "regionB"); !slices.Equal(r.Events, []string{"SendB", "FenceB", "FenceA"}) {
		t.Fatal(r)
	}
	prove(cross, "regionA")
	prove(cross, "regionC")
	for _, tc := range []struct {
		good, bad string
		events    []string
	}{
		{"grant.gt", broken, []string{"ConfirmCleanup", "Recheck", "Observe", "LoseEvidence", "Regrant"}},
		{"delivery.gt", cross, []string{"SendB", "FenceB", "FenceA", "ArriveB"}},
	} {
		r := verifyRun(verify.Counterexample, "explore", tc.bad)
		if !slices.Equal(r.Events, tc.events) {
			t.Fatalf("expected %v, got %v", tc.events, r.Events)
		}
		trace := filepath.Join(t.TempDir(), "trace.json")
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(trace, data, 0600); err != nil {
			t.Fatal(err)
		}
		replay := verifyRun(verify.Counterexample, "explore", tc.bad, "--replay", trace)
		if !slices.Equal(replay.Events, tc.events) {
			t.Fatal(replay)
		}
		verifyRun(verify.Tested, "explore", tc.good, "--replay", trace)
	}
	deny := mutate(t, "grant.gt", "s.cachedDone && s.done", "false")
	prove(deny, "safe")
	out := run(false, "test", deny)
	if !strings.Contains(string(out), "FAIL testCleanupAndUnused") {
		t.Fatalf("expected rejection of deny-all: %s", out)
	}
	t.Log("deny-all proved safe, rejected by positive scenario")
}
