package recipe

import (
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/synth"
)

const webDirectives = `package web
//go4t:web-application-v1 example.org/api/v1.WebApplication example.org/api/v1.Database
//go4t:inputs Spec.Suspended Spec.DatabaseRef Spec.SecretRef
//go4t:workload Spec.Image Spec.Config Spec.Replicas Spec.Port
//go4t:ready Status.Conditions
`

const webLaws = `law pause(o Observation) requires o.suspended { intent(o) == Pause }
law database(o Observation) requires !o.suspended requires !o.databaseReady { intent(o) == WaitDatabase }
law secret(o Observation) requires !o.suspended requires o.databaseReady requires !o.secretReady { intent(o) == WaitSecret }
law maintain(o Observation) requires !o.suspended requires o.databaseReady requires o.secretReady { intent(o) == Maintain }
`

func TestWebPolicyRejectsUniqueButUnsafeIntent(t *testing.T) {
	// These inputs have exactly one result per row. They must fail a recipe
	// obligation before attempting to resolve the example.org Go import.
	for _, tc := range []struct{ before, after, obligation string }{
		{"== Maintain", "== Pause", "webCanProgress"},
		{"== WaitSecret", "== Maintain", "webSecretRequired"},
		{"== WaitDatabase", "== Maintain", "webBothMissing"},
		{"== Pause", "== Maintain", "webPause"},
	} {
		bad := strings.Replace(webLaws, tc.before, tc.after, 1)
		files, err := Generate(webDirectives + bad)
		if err == nil || files != nil || !strings.Contains(err.Error(), tc.obligation) {
			t.Errorf("expected %s to reject policy: %v", tc.obligation, err)
		}
	}
}

func TestWebPlanMutations(t *testing.T) {
	table, err := synth.Analyze(webDirectives + webLaws + webSignature)
	if err != nil {
		t.Fatal(err)
	}
	intent, err := synth.Emit(table)
	if err != nil {
		t.Fatal(err)
	}
	prelude := header + string(intent) + "\n" + webTypes + "\n"
	if _, err := specialize(prelude+webPlan, "web"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ before, after, obligation string }{
		{"if f.deleting", "if false", "webDeletionBypassesGates"},
		{"NoReason | ChildBlocked | ChildTerminating => later", "NoReason | ChildTerminating => later", "webBlockerPreventsRepair"},
		{"if changed { d{action: Publish} }", "if true { d{action: Publish} }", "webCreateInOrder"},
		{"if f.available", "if true", "webRolloutRequired"},
	} {
		mutant := strings.Replace(webPlan, tc.before, tc.after, 1)
		if _, err := specialize(prelude+mutant, "web"); err == nil || !strings.Contains(err.Error(), tc.obligation) {
			t.Errorf("expected %s to reject %q: %v", tc.obligation, tc.after, err)
		}
	}
}

func TestWebApplicationControlsWaitPrecedence(t *testing.T) {
	// The alternative policy waits for the Secret first. No recipe change or
	// hard-coded priority check may prevent that choice when both are missing.
	alt := strings.Replace(webLaws, "requires !o.databaseReady", "requires o.secretReady requires !o.databaseReady", 1)
	alt = strings.Replace(alt, "requires o.databaseReady requires !o.secretReady", "requires !o.secretReady", 1)
	table, err := synth.Analyze(webDirectives + alt + webSignature)
	if err != nil {
		t.Fatal(err)
	}
	intent, err := synth.Emit(table)
	if err != nil {
		t.Fatal(err)
	}
	const expected = `
 law secretHasPriority() {
  decide(Facts(false, true, false, Missing, Missing, Unseen, Unseen, Unseen, false, false)).reason == SecretMissing
 }
`
	if _, err := specialize(header+string(intent)+"\n"+webTypes+"\n"+webPlan+expected, "web"); err != nil {
		t.Fatal(err)
	}
}
