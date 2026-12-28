package nativesynth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/synth"
	"github.com/reoring/go4t/verify"
)

func TestNativePlanEvidence(t *testing.T) {
	const source = `package policy
//go4t:fact decide.logged = x.log
//go4t:yield Publish = true
//go4t:yield Wait = false
type Facts = { active: Bool, logged: Bool }
type Action = Wait | Publish
synth func decide(o Facts) Action
law active(o Facts) requires o.active { decide(o) == Publish }
law idle(o Facts) requires !o.active { decide(o) == Wait }
invariant loggedActive(o Facts) requires o.logged && o.active { decide(o) == Publish }
`
	var r Report
	p, err := r.assemble(Request{Source: []byte(source), AutoPlan: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Stages) != 1 || len(r.Stages) != 1 || r.Stages[0].Expected != 4 || r.Stages[0].Plan == nil {
		t.Fatalf("lost original stage: %+v", r)
	}
	plan := r.Stages[0].Plan
	if plan.Validated != 4 || !slices.Equal(plan.Unused, []string{"logged"}) || !slices.Equal(p.Stages[0].Axes, []string{"active", "logged"}) {
		t.Fatalf("pruned the original comparison domain: %+v, %+v", plan, p.Stages[0].Axes)
	}
	if p.Stages[0].Facts[1].Text != "x.log" || p.Yields["Publish"].Text != "true" || p.Yields["Wait"].Text != "false" {
		t.Fatal("planning dropped a native binding")
	}
	if len(r.Obligations) != 1 || r.Obligations[0].Name != "loggedActive" || r.Obligations[0].Premises != 1 {
		t.Fatalf("lost original claim domain: %+v", r.Obligations)
	}
}

func TestNativeAutoPlanRejectsAuthoredPartition(t *testing.T) {
	for _, directive := range []string{"//go4t:stage gate missing.gt", "//go4t:from allow.active = gate.eligible"} {
		r, files, ref := Run(context.Background(), Request{Source: []byte(entrySource + directive + "\n"), AutoPlan: true})
		if r.Phase != "planning" || r.Verdict != verify.Unsupported || !strings.Contains(r.Reason, "--plan auto") || files != nil || ref != nil {
			t.Fatalf("%s: %+v", directive, r)
		}
	}
}

func TestNativeObligationFailure(t *testing.T) {
	for _, tc := range []struct {
		claim   string
		auto    bool
		verdict verify.Verdict
	}{
		{"invariant positive(o Facts) requires o.enabled { eligible(o) == false }", true, verify.Counterexample},
		{"invariant positive(o Facts) requires o.enabled { eligible(o) == true } proof { absurd }", false, verify.Unknown},
	} {
		r, files, ref := Run(context.Background(), Request{Source: []byte(stageSource + tc.claim + "\n"), AutoPlan: tc.auto})
		if r.Phase != "obligations" || r.Verdict != tc.verdict || r.Synthesis != "SYNTHESIZED" || r.Raw != nil || files != nil || ref != nil {
			t.Fatalf("wrong publication gate: %+v", r)
		}
		if len(r.Stages) != 1 || r.Stages[0].Synthesis != "SYNTHESIZED" || r.Stages[0].Core != nil || (r.Stages[0].Plan != nil) != tc.auto || len(r.Obligations) != 1 {
			t.Fatalf("lost defining evidence: %+v", r)
		}
		claim := r.Obligations[0]
		if tc.verdict == verify.Counterexample {
			if claim.Name != "positive" || !claim.Input["enabled"] || claim.Expected != "false" || claim.Actual != "true" {
				t.Fatalf("missing confirmed witness: %+v", claim)
			}
		} else if claim.Input != nil || !strings.Contains(r.Reason, "absurd") {
			t.Fatalf("misreported failed proof: %+v", r)
		}
	}
}

func TestNativeExplicitStageObligations(t *testing.T) {
	dir := t.TempDir()
	const entry = entrySource + `//go4t:stage gate selection.gt
//go4t:from allow.active = gate.eligible
invariant positive(o Facts) requires o.active && o.ready { allow(o) == true }
`
	req := Request{Input: filepath.Join(dir, "entry.gt"), Source: []byte(entry)}
	if err := os.WriteFile(req.Input, req.Source, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, result := range []string{"true", "false"} {
		source := stageSource + "invariant positive(o Facts) requires o.enabled { eligible(o) == " + result + " }\n"
		if err := os.WriteFile(filepath.Join(dir, "selection.gt"), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		var r Report
		if result == "true" {
			if _, err := r.assemble(req); err != nil {
				t.Fatal(err)
			}
		} else {
			failed, files, ref := Run(context.Background(), req)
			if failed.Phase != "obligations" || failed.Verdict != verify.Counterexample || !strings.Contains(failed.Reason, "selection.gt") || files != nil || ref != nil {
				t.Fatalf("lost upstream failure: %+v", failed)
			}
			r = failed
		}
		if len(r.Stages) != 2 || r.Stages[0].Alias != "gate" || r.Stages[1].Alias != "allow" || len(r.Obligations) != 2 || r.Obligations[0].Name != "gate.positive" || r.Obligations[1].Name != "allow.positive" {
			t.Fatalf("ambiguous stage evidence: %+v", r)
		}
	}
}

func TestNativeInvalidClaimDoesNotCertifyDefinition(t *testing.T) {
	source := stageSource + "invariant invalid(o Facts) requires o.missing { eligible(o) }\n"
	r, files, ref := Run(context.Background(), Request{Source: []byte(source), AutoPlan: true})
	if r.Synthesis != "" || r.Phase != "obligations" || r.Verdict != verify.Unsupported || files != nil || ref != nil {
		t.Fatalf("claim rejected before defining proof yet success reported: %+v", r)
	}
}

func TestNativeTypedProofFailure(t *testing.T) {
	err := fmt.Errorf("stage.gt: %w", &synth.Failure{Phase: "proof", Outcome: "UNKNOWN", Err: errors.New("UNSUPPORTED: tactic stuck")})
	phase, status, verdict := synthesisFailure(err)
	if phase != "proof" || status != "UNKNOWN" || verdict != verify.Unknown {
		t.Fatalf("diagnostic text overrode typed failure: %s %s %s", phase, status, verdict)
	}
}
