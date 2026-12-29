package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/verify"
)

func compositionInput(t *testing.T, model string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "composition", model+".gt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestProveComposition(t *testing.T) {
	for _, tc := range []struct {
		model, name string
		effect      string
		flags       []string
	}{
		{"grant", "Lifecycle", "safeStep", nil},
		{"relay", "Relay", "", nil},
		{"delivery", "Delivery", "", []string{"--strengthen", "auto"}},
		{"rotation", "Rotation", "correctGrant", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := toolsModule(t)
			model := compositionInput(t, tc.model)
			toolsWrite(t, filepath.Join(dir, "model.gt"), model)
			args := []string{"model.gt", "--composition", tc.name, "--emit-proof", "review"}
			r, out := proveCLI(t, dir, verify.Proved, append(args, tc.flags...)...)
			c := r.Composition
			if c == nil || c.Name != tc.name || c.Effect != tc.effect || c.Trace != nil || r.Subject != r.Proof.Subject || r.ExecutionLength != "unbounded" {
				t.Fatalf("wrong subject: %s", out)
			}
			if tc.model == "delivery" {
				want := []string{"closedA && pendingA => invalidatedA", "closedB && pendingB => invalidatedB", "closedC && pendingC => invalidatedC"}
				if len(r.Candidates) != 72 || r.Direct == nil || r.Observation == nil || !slices.Equal(r.Kept, want) || len(c.Selected) != len(want) {
					t.Fatalf("missing projected helpers: %s", out)
				}
			} else if r.Observation != nil {
				t.Fatal("direct proof enumerated the state space")
			}
			frames := map[string]string{}
			for _, o := range c.Obligations {
				if o.Status != "PROVED" {
					t.Fatalf("unproved obligation: %+v", o)
				}
				if o.Kind == "frame" {
					frames[o.Event] = o.Component
				}
			}
			for _, owner := range c.Components {
				for _, event := range owner.Events {
					if frames[event] != owner.Name {
						t.Fatalf("missing frame for %s: %v", event, frames)
					}
				}
			}
			for file, expected := range map[string]string{"evidence.json": out, "model.gt": model} {
				got, err := os.ReadFile(filepath.Join(dir, "review", file))
				if err != nil || !bytes.Equal(got, []byte(expected)) {
					t.Fatalf("bundle %s: %v", file, err)
				}
			}
			if out, diag, code := toolsCommand(t, dir, "", "check", "review"); code != 0 {
				t.Fatalf("check emitted laws: %s%s", out, diag)
			}
			if out, diag, code := toolsCommand(t, dir, "", "test", "model.gt"); code != 0 || !strings.Contains(out, "PASS test") {
				t.Fatalf("positive examples: %s%s", out, diag)
			}
			bfs := verificationCommand(t, dir, verify.Exhaustive, "explore", "model.gt")
			t.Logf("%s: %d reachable states, %d checked obligations, %d proof branches", tc.name, bfs.Checked, len(c.Obligations), r.Proof.Branches)
		})
	}
}

func TestProveCompositionCounterexamples(t *testing.T) {
	for _, tc := range []struct {
		model, plan, before, after, failed, owner string
		path                                      []string
	}{
		{"grant", "Lifecycle", "s.cachedDone && s.done", "s.cachedDone", "safe", "Grant", []string{"ConfirmCleanup", "Recheck", "Observe", "LoseEvidence", "Regrant"}},
		{"delivery", "Delivery", "invalidatedA: s.pendingA, visibleA: false}", "invalidatedA: s.pendingA, visibleA: false, invalidatedB: false}", "safe", "B", []string{"SendB", "FenceB", "FenceA", "ArriveB"}},
		{"rotation", "Rotation", "s.fenced && s.done && s.complete", "s.fenced && s.done", "correctGrant", "Grant", []string{"Clean", "Recheck", "AddTarget", "Fence", "Regrant"}},
		{"rotation", "Rotation", "s.fenced && s.done && s.complete", "s.fenced && s.priorDone && s.complete", "correctGrant", "Grant", []string{"ReceivePrior", "Scan", "Fence", "Regrant"}},
		{"rotation", "Rotation", "s.pending && !s.fenced", "s.pending", "safe", "Delivery", []string{"Clean", "Recheck", "Scan", "SendOld", "Fence", "Regrant", "ArriveOld"}},
		{"relay", "Relay", "State(false, false, false, false)", "State(false, true, false, false)", "safe", "", []string{}},
	} {
		t.Run(tc.plan+"/"+tc.failed, func(t *testing.T) {
			dir := toolsModule(t)
			good := compositionInput(t, tc.model)
			bad := strings.Replace(good, tc.before, tc.after, 1)
			toolsWrite(t, filepath.Join(dir, "bad.gt"), bad)
			r, out := proveCLI(t, dir, verify.Counterexample, "bad.gt", "--composition", tc.plan, "--emit-proof", "review")
			if r.Events == nil || !slices.Equal(*r.Events, tc.path) || r.Composition == nil || r.Composition.Trace == nil || r.Composition.Trace.Failed != tc.failed || r.Composition.Trace.Component != tc.owner {
				t.Fatalf("wrong violating prefix: %s", out)
			}
			if _, err := os.Stat(filepath.Join(dir, "review")); !os.IsNotExist(err) {
				t.Fatal("published a failed certificate")
			}
			if tc.failed == "safe" && len(tc.path) > 0 {
				toolsWrite(t, filepath.Join(dir, "trace.json"), out)
				toolsWrite(t, filepath.Join(dir, "good.gt"), good)
				verificationCommand(t, dir, verify.Counterexample, "explore", "bad.gt", "--replay", "trace.json")
				verificationCommand(t, dir, verify.Tested, "explore", "good.gt", "--replay", "trace.json")
			}
		})
	}
}

func TestProveCompositionAcrossOwners(t *testing.T) {
	// Preparing uses an external observation. Only enabled can be read from
	// Source for auto strengthening. Both groups see the whole event alphabet.
	const src = `package observed
//go4t:composition Access
//go4t:component Source
//go4t:owns enabled locked
//go4t:events Unlock
//go4t:guarantee sourceSafe
//go4t:component Consumer
//go4t:owns ready used
//go4t:events Prepare Use
//go4t:guarantee safe
//go4t:reads enabled
type State = {enabled: Bool, locked: Bool, ready: Bool, used: Bool}
type Event = Unlock | Prepare | Use deriving Debug
func initial() State { State(false, true, false, false) }
func step(s State, e Event) State {
  match e {
    Unlock => s{enabled: true, locked: false}
    Prepare => s{ready: s.enabled}
    Use => s{used: s.ready}
  }
}
func sourceSafe(s State) Bool { !s.enabled || !s.locked }
func safe(s State) Bool { !s.used || s.enabled }
func readyEnabled(s State) Bool { !s.ready || s.enabled }
`
	dir := toolsModule(t)
	file := toolsWrite(t, filepath.Join(dir, "model.gt"), src)
	r, out := proveCLI(t, dir, verify.Proved, file, "--composition", "Access", "--strengthen", "auto")
	if r.Observation == nil || !slices.Contains(r.Kept, "ready => enabled") {
		t.Fatalf("missing cross-owner helper: %s", out)
	}
	toolsWrite(t, file, strings.Replace(src, "//go4t:reads enabled", "", 1))
	proveCLI(t, dir, verify.Unknown, file, "--composition", "Access", "--strengthen", "auto")
	r, out = proveCLI(t, dir, verify.Proved, file, "--composition", "Access", "--candidate", "readyEnabled")
	if r.Observation == nil || !slices.Equal(r.Kept, []string{"readyEnabled"}) {
		t.Fatalf("explicit helper not proved: %s", out)
	}
}

func TestProveCompositionControls(t *testing.T) {
	dir := toolsModule(t)
	file := filepath.Join(dir, "model.gt")
	relay := compositionInput(t, "relay")
	// The write violates ownership but clearing the peer's open bit is safe.
	toolsWrite(t, file, strings.Replace(relay, "grantA: false, openA: false}", "grantA: false, openA: false, openB: false}", 1))
	plain, _ := proveCLI(t, dir, verify.Proved, "model.gt")
	r, out := proveCLI(t, dir, verify.Unknown, "model.gt", "--composition", "Relay")
	if plain.Subject == r.Subject || r.Composition == nil || r.Composition.Trace == nil || r.Composition.Trace.Report.Verdict != verify.Exhaustive {
		t.Fatalf("frame is not a reachable failure: %s", out)
	}
	found := false
	for _, o := range r.Composition.Obligations {
		if o.Kind == "frame" && o.Event == "CloseA" && o.Status == "UNKNOWN" {
			found = true
		}
	}
	if !found {
		t.Fatalf("wrong ownership diagnostic: %s", out)
	}
	proveCLI(t, dir, verify.Bounded, "model.gt", "--composition", "Relay", "--states", "1")
	toolsWrite(t, file, compositionInput(t, "delivery"))
	proveCLI(t, dir, verify.Bounded, "model.gt", "--composition", "Delivery", "--strengthen", "auto", "--pairs", "1")
	toolsWrite(t, file, strings.Replace(relay, "//go4t:component B", "//go4t:component A", 1))
	for _, args := range [][]string{{"--composition", "Relay"}, {"--composition", ""}, {"--composition", "Relay", "--composition", "Relay"}} {
		if out, _, status := toolsCommand(t, dir, "", append([]string{"prove", "model.gt"}, args...)...); status == 0 || strings.Contains(out, `"verdict":"PROVED"`) {
			t.Fatalf("accepted invalid plan: %v %s", args, out)
		}
	}
}
