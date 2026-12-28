package main

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/examples/freshness/after"
	"github.com/reoring/go4t/examples/freshness/before"
	"github.com/reoring/go4t/verify"
)

type deadlineGate struct {
	now, next int64
	actions   string
}

func (g *deadlineGate) Now() int64 { return g.now }
func (g *deadlineGate) ObserveWakeRequest() bool {
	g.now = g.next
	return false
}
func (g *deadlineGate) Open()  { g.actions += "Open" }
func (g *deadlineGate) Drain() { g.actions += "Drain" }

func TestFreshnessDeadline(t *testing.T) {
	dir := filepath.Join("..", "..", "examples", "freshness")
	runCheck := func(want verify.Verdict, flags ...string) (freshnessReport, string) {
		t.Helper()
		out, stderr, code := toolsCommand(t, dir, "", append([]string{"freshness", "deadline.gt"}, flags...)...)
		var r freshnessReport
		if err := json.Unmarshal([]byte(out), &r); err != nil || r.Verdict != want || (code == 0) != (want == verify.Proved || want == verify.Exhaustive) {
			t.Fatalf("%v: want %s, exit %d: %s\n%s", flags, want, code, out, stderr)
		}
		return r, out
	}
	runCheck(verify.Proved)
	r, output := runCheck(verify.Counterexample, "--go", "before", "--func", "Reconcile")
	if len(r.Obligations) != 2 || len(r.Uses) != 2 {
		t.Fatalf("expected both signed paths: %+v", r)
	}
	for _, u := range r.Uses {
		if u.Established == nil || !strings.Contains(u.Established.At, "gate.go:") || len(u.Changes) != 1 || u.Changes[0].Call != "Gate.ObserveWakeRequest" || u.Changes[0].At == "" || u.Consumed.At == "" {
			t.Fatalf("missing call locations: %+v", u)
		}
	}
	for _, o := range r.Obligations {
		if !o.Fact.Negated {
			if o.Verdict != verify.Proved {
				t.Fatalf("a fixed deadline stays expired: %+v", o)
			}
			continue
		}
		if o.Verdict != verify.Counterexample || len(o.Inputs) != 2 {
			t.Fatalf("missing counterexample: %+v", o)
		}
		// Reproduce the model witness in the two actual Go functions. The
		// explicit schedule, not the law, establishes the concrete bug.
		var worlds [2]struct{ Now, Deadline int64 }
		data, err := json.Marshal(o.Inputs)
		if err != nil || json.Unmarshal(data, &worlds) != nil {
			t.Fatalf("invalid witness: %v", o.Inputs)
		}
		old, next := worlds[0], worlds[1]
		if old.Now != old.Deadline-1 || next.Now != old.Deadline || next.Deadline != old.Deadline {
			t.Fatalf("expected the one-nanosecond boundary: %+v", worlds)
		}
		prior := deadlineGate{now: old.Now, next: next.Now}
		fixed := prior
		before.Reconcile(&prior, old.Deadline)
		after.Reconcile(&fixed, old.Deadline)
		if prior.actions != "Open" || fixed.actions != "Drain" {
			t.Fatalf("before=%q after=%q", prior.actions, fixed.actions)
		}
		t.Logf("now %d → %d, deadline %d: before=%s after=%s", old.Now, next.Now, old.Deadline, prior.actions, fixed.actions)
	}
	trace := toolsWrite(t, filepath.Join(t.TempDir(), "trace.json"), output)
	runCheck(verify.Counterexample, "--go", "before", "--func", "Reconcile", "--replay", trace)
	fixed, _ := runCheck(verify.Exhaustive, "--go", "after", "--func", "Reconcile", "--against", "before")
	if fixed.Before == nil || fixed.Before.Verdict != verify.Counterexample || len(fixed.Obligations) != 0 || fixed.Checked != 2 {
		t.Fatalf("expected re-observation on both paths: %+v", fixed)
	}
	runCheck(verify.Unsupported, "--go", "after", "--func", "Reconcile", "--replay", trace)
}

func TestVerifiedTime(t *testing.T) {
	dir := filepath.Join("..", "..", "examples", "verified-time")
	if err := run([]string{"check", dir}); err != nil {
		t.Fatal(err)
	}
	safe := verificationCommand(t, dir, verify.Exhaustive, "explore", ".", "--invariant", "safe")
	t.Logf("safe: %s, %d states", safe.Verdict, safe.Checked)
	for _, tc := range []struct {
		name   string
		events []string
	}{
		{"stale", []string{"Observe", "Tick", "APIReturn", "Send"}},
		{"unguarded", []string{"Observe", "APIReturn", "Send", "Tick", "Receive"}},
	} {
		r := verificationCommand(t, dir, verify.Counterexample, "explore", ".", "--invariant", tc.name)
		if !slices.Equal(r.Events, tc.events) {
			t.Fatalf("%s: unexpected violating schedule: %v", tc.name, r.Events)
		}
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		report := toolsWrite(t, filepath.Join(t.TempDir(), "trace.json"), string(data))
		verificationCommand(t, dir, verify.Tested, "explore", ".", "--invariant", "safe", "--replay", report)
		t.Logf("%s: %v, safe on replay", tc.name, r.Events)
	}
}

func TestFreshnessRevocation(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "grant.gt"), `package grants
type World = World{granted: Bool}
func allowed(w World) Bool { w.granted }
func mayRevoke(old World, next World) Bool { !next.granted || old.granted }
//go4t:observe permission allowed
//go4t:interfere prepare mayRevoke
//go4t:require publish allowed
`)
	toolsWrite(t, filepath.Join(dir, "policy.go"), `package gate
func permission() bool { return true }
func prepare() {}
func publish() {}
func stale() {
  if !permission() { return }
  prepare()
  publish()
}
type Controller struct{}
func (Controller) recheck() {
  if !permission() { return }
  prepare()
  if permission() { publish() }
}
`)
	verificationCommand(t, dir, verify.Counterexample, "freshness", "grant.gt", "--go", ".", "--func", "stale")
	verificationCommand(t, dir, verify.Exhaustive, "freshness", "grant.gt", "--go", ".", "--func", "Controller.recheck")
}

func TestFreshnessMixedObligations(t *testing.T) {
	dir := toolsModule(t)
	// world collides with the exported record. The two counterexamples
	// require opposite input pairs; the impossible premise has no witness.
	toolsWrite(t, filepath.Join(dir, "mixed.gt"), `package mixed
type World = World{enabled: Bool}
func world(w World) Bool { w.enabled }
func keep(a World, b World) Bool { a.enabled == b.enabled }
func change(a World, b World) Bool { true }
func blocked(a World, b World) Bool { !a.enabled }
law _go4tStable() { true }
//go4t:stable world under keep
//go4t:stable world under change
//go4t:stable world under blocked
//go4t:stable !world under change
//go4t:stable !world under keep
`)
	run := func(flags ...string) freshnessReport {
		t.Helper()
		out, stderr, code := toolsCommand(t, dir, "", append([]string{"freshness", "mixed.gt"}, flags...)...)
		var r freshnessReport
		if err := json.Unmarshal([]byte(out), &r); err != nil || code != 1 || r.Verdict != verify.Counterexample {
			t.Fatalf("%v: exit %d: %s\n%s", flags, code, out, stderr)
		}
		return r
	}
	r := run()
	want := []verify.Verdict{verify.Proved, verify.Counterexample, verify.Unknown, verify.Counterexample, verify.Proved}
	if r.Checked != uint64(len(want)) || len(r.Obligations) != len(want) {
		t.Fatalf("missing obligations: %+v", r)
	}
	for i, o := range r.Obligations {
		if o.Verdict != want[i] || !strings.HasPrefix(o.Law, "law _go4tStable_(") {
			t.Fatalf("obligation %d: %+v", i, o)
		}
	}
	miss := r.Obligations[2]
	if miss.Checked != 4 || !strings.Contains(miss.Reason, "requires can never hold") || !strings.Contains(miss.Reason, "no counterexample in the finite World domain") {
		t.Fatalf("missing independent diagnostic: %+v", miss)
	}
	for _, i := range []int{1, 3} {
		o := r.Obligations[i]
		if len(o.Inputs) != 2 || o.Inputs[0].(map[string]any)["Enabled"] != (i == 1) || o.Inputs[1].(map[string]any)["Enabled"] != (i == 3) {
			t.Fatalf("wrong signed witness: %+v", o)
		}
	}
	// Turn only the first witness into a safe pair. Replaying must not use
	// the saved verdict or rerun the proof, nor affect the second witness.
	r.Obligations[1].Inputs[1] = r.Obligations[1].Inputs[0]
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	trace := toolsWrite(t, filepath.Join(dir, "trace.json"), string(data))
	replayed := run("--replay", trace)
	if replayed.Checked != 2 || len(replayed.Obligations) != 2 ||
		replayed.Obligations[0].Verdict != verify.Tested || replayed.Obligations[1].Verdict != verify.Counterexample ||
		replayed.Obligations[0].Checked != 1 || replayed.Obligations[1].Checked != 1 {
		t.Fatalf("independent replay results: %+v", replayed)
	}
}

func TestFreshnessFailsClosed(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "policy.gt"), `package gate
type World = World{granted: Bool}
func allowed(w World) Bool { w.granted }
//go4t:observe permission allowed
//go4t:require publish allowed
`)
	toolsWrite(t, filepath.Join(dir, "policy.go"), `package gate
func permission() bool { return true }
func publish() {}
func noGuard(b bool) { if b || permission() { publish() } }
func noUse() { permission() }
`)
	verificationCommand(t, dir, verify.Unsupported, "freshness", "policy.gt")
	verificationCommand(t, dir, verify.Unsupported, "freshness", "policy.gt", "--go", ".", "--func", "noUse")
	verificationCommand(t, dir, verify.Unknown, "freshness", "--go", ".", "--func", "noGuard", "policy.gt")
	toolsWrite(t, filepath.Join(dir, "empty.json"), `{}`)
	for _, args := range [][]string{
		{"--go", "."}, {"--func", "noGuard"}, {"--against", "."}, {"--timeout", "0s"}, {"--replay", "empty.json"},
	} {
		if _, _, code := toolsCommand(t, dir, "", append([]string{"freshness", "policy.gt"}, args...)...); code == 0 {
			t.Fatalf("accepted %v", args)
		}
	}
}
