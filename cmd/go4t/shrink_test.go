package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/verify"
)

const shrinkMachine = `package machine
type Event = Wait | Arm | Fire
type State = Idle | Waiting | Ready | Broken deriving Eq
func initial() State { Idle }
func step(s State, e Event) State {
 match e {
  Wait => Waiting
  Arm => Ready
  Fire => if s == Ready { Broken } else { s }
 }
}
func safe(s State) Bool { s != Broken }
func started(s State) Bool { s != Idle }
`

func safetyReduction(t *testing.T, dir string, want verify.Verdict, args ...string) shrinkEvidence {
	t.Helper()
	out, stderr, status := toolsCommand(t, dir, "", append([]string{"shrink", "model.gt", "--witness", "input.json"}, args...)...)
	var r shrinkEvidence
	if err := contract.DecodeStrict([]byte(out), &r); err != nil || r.Verdict != want || (status == 0) != (want == verify.Counterexample) {
		t.Fatalf("shrink %q: exit %d, %s %s (%v)", args, status, out, stderr, err)
	}
	if want != verify.Counterexample && (r.Minimal || r.ShrinkWitness != nil || r.WitnessDigest != "" || r.Reason == "") {
		t.Fatalf("unconfirmed evidence: %s", out)
	}
	return r
}

func TestShrinkSafetyAndReplay(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), shrinkMachine)
	input := `{"verdict":"COUNTEREXAMPLE","checked":4,"events":["Wait","Wait","Arm","Fire"]}`
	toolsWrite(t, filepath.Join(dir, "input.json"), input)
	bundle := filepath.Join(dir, "reduced")
	r := safetyReduction(t, dir, verify.Counterexample, "--emit-witness", bundle)
	want := []string{"Arm", "Fire"}
	id := verify.FailureID{Domain: "safety", Property: "safe", Kind: "INVARIANT_VIOLATED"}
	if !r.Minimal || r.ShrinkWitness == nil || !slices.Equal(r.Events, want) || r.Checked != 3 || r.Failure != id || r.Calls < 3 {
		t.Fatalf("wrong reduction: %+v", r)
	}
	if !contract.ValidSHA256(r.SourceDigest) || !contract.ValidSHA256(r.Subject) || !contract.ValidSHA256(r.Protocol) ||
		!contract.ValidBuild(r.Tool) || r.InputDigest != abstractSHA([]byte(input)) {
		t.Fatalf("missing replay identity: %+v", r)
	}
	artifact := filepath.Join(bundle, "witness.json")
	data, err := os.ReadFile(artifact)
	if err != nil || r.WitnessDigest != abstractSHA(data) {
		t.Fatalf("wrong witness digest: %s %v", data, err)
	}
	evidence, err := os.ReadFile(filepath.Join(bundle, "evidence.json"))
	var saved shrinkEvidence
	if err != nil || contract.DecodeStrict(evidence, &saved) != nil || saved.WitnessDigest != r.WitnessDigest || saved.Subject != r.Subject {
		t.Fatalf("wrong published evidence: %s %v", evidence, err)
	}
	replay := verificationCommand(t, dir, verify.Counterexample, "explore", "model.gt", "--replay", artifact)
	if !slices.Equal(replay.Events, want) || replay.Checked != r.Checked {
		t.Fatalf("replay: %+v", replay)
	}
	if _, _, status := toolsCommand(t, dir, "", "shrink", "model.gt", "--witness", artifact, "--emit-witness", bundle); status == 0 {
		t.Fatal("accepted existing destination")
	}
	if after, err := os.ReadFile(filepath.Join(bundle, "evidence.json")); err != nil || string(after) != string(evidence) {
		t.Fatal("existing evidence changed")
	}
}

func TestShrinkInitialAndBudget(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), shrinkMachine)
	// A genuine initial violation omits events; do not infer it from a
	// missing field alone. Both original and final replay must be charged.
	out, stderr, status := toolsCommand(t, dir, "", "explore", "model.gt", "--invariant", "started")
	if status != 1 || !strings.Contains(out, `"COUNTEREXAMPLE"`) {
		t.Fatalf("initial violation: %d %s %s", status, out, stderr)
	}
	toolsWrite(t, filepath.Join(dir, "input.json"), out)
	bundle := filepath.Join(dir, "initial")
	cut := safetyReduction(t, dir, verify.Bounded, "--invariant", "started", "--budget", "1", "--emit-witness", bundle)
	if _, err := os.Stat(bundle); !os.IsNotExist(err) || cut.Calls != 1 {
		t.Fatalf("published without confirmation: %+v (%v)", cut, err)
	}
	r := safetyReduction(t, dir, verify.Counterexample, "--invariant", "started", "--budget", "2", "--emit-witness", bundle)
	if !r.Minimal || r.Calls != 2 || r.ShrinkWitness == nil || r.Events == nil || len(r.Events) != 0 || r.Checked != 1 ||
		r.Failure.Property != "started" || r.Subject != cut.Subject || r.Protocol == cut.Protocol {
		t.Fatalf("initial reduction: %+v", r)
	}
	// A raw report cannot tell us which property to check. The default
	// invariant holds initially and must not inherit a failure from input.
	safetyReduction(t, dir, verify.Tested)
}

func TestShrinkRejectsInvalidWitness(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), shrinkMachine)
	for _, tc := range []struct{ name, input, diagnostic string }{
		{"unknown suffix", `{"verdict":"COUNTEREXAMPLE","checked":3,"events":["Arm","Fire","Typo"]}`, "unknown event"},
		{"null suffix", `{"verdict":"COUNTEREXAMPLE","checked":3,"events":["Arm","Fire",null]}`, "null"},
		{"duplicate path", `{"verdict":"COUNTEREXAMPLE","checked":3,"events":[],"events":["Arm","Fire"]}`, "duplicate"},
		{"other scope", `{"verdict":"COUNTEREXAMPLE","checked":3,"events":["Arm","Fire"],"contract":{}}`, "contract"},
		{"not a violation", `{"verdict":"BOUNDED","checked":3,"events":["Arm","Fire"]}`, "COUNTEREXAMPLE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			toolsWrite(t, filepath.Join(dir, "input.json"), tc.input)
			bundle := filepath.Join(dir, "rejected")
			out, stderr, status := toolsCommand(t, dir, "", "shrink", "model.gt", "--witness", "input.json", "--emit-witness", bundle)
			if _, err := os.Stat(bundle); !os.IsNotExist(err) || status == 0 || !strings.Contains(stderr, tc.diagnostic) {
				t.Fatalf("expected rejection: %d %s %s (%v)", status, out, stderr, err)
			}
		})
	}
}
