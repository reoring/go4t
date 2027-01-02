package recipe

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/machinesynth"
)

// Use the research table as an independent fixture for the contract layer.
// CLI tests exercise actual synthesis before crossing this boundary.
func compatibilityModel(t *testing.T) machinesynth.FiniteIR {
	t.Helper()
	data, err := os.ReadFile("../machinesynth/testdata/configmap.ir.json")
	if err != nil {
		t.Fatal(err)
	}
	var ir machinesynth.FiniteIR
	if err := json.Unmarshal(data, &ir); err != nil {
		t.Fatal(err)
	}
	return ir
}

func TestBoundContractChanges(t *testing.T) {
	ir := compatibilityModel(t)
	input := func(data string) APIInput { return APIInput{Binding: []byte(data)} }
	stable := machinesynth.Compatibility{Compatible: true}
	pair := &machinesynth.CheckedDiff{Model: &machinesynth.DiffReport{Backward: stable, Rollback: stable}, Before: ir, After: ir}
	for _, tc := range []struct {
		from, to, forward, reverse string
		sameSchema                 bool
	}{
		{`"Toggle":"T","Refresh":"R"`, `"Refresh":"R","Toggle":"T"`, "", "", true},
		{`"T"`, `"X"`, "CODE_REMOVED", "CODE_REMOVED", false},
		{`"Toggle":"T","Refresh":"R"`, `"Toggle":"R","Refresh":"T"`, "CODE_REASSIGNED", "CODE_REASSIGNED", true},
		{"ConfigDelivery", "Notification", "KIND_CHANGED", "KIND_CHANGED", false},
		{"configdeliveries", "notices", "PLURAL_CHANGED", "PLURAL_CHANGED", false},
		{"message", "other", "KEY_CHANGED", "KEY_CHANGED", true},
		{"Enabled", "Paused", "WHEN_CHANGED", "WHEN_CHANGED", true},
		{`,"configMap":{"when":"Enabled","key":"message"}`, ``, "VALUE_DROPPED", "VALUE_REQUIRED", false},
	} {
		t.Run(tc.from+"->"+tc.to, func(t *testing.T) {
			changed := strings.Replace(deliveryBinding, tc.from, tc.to, 1)
			r, err := CompareAPI(pair, input(deliveryBinding), input(changed))
			if err != nil {
				t.Fatal(err)
			}
			if (r.Before.CRDSHA256 == r.After.CRDSHA256) != tc.sameSchema || r.Before.BindingSHA256 == r.After.BindingSHA256 {
				t.Fatalf("wrong contract identities: %+v", r)
			}
			for _, want := range []struct {
				got    APIDirection
				reason string
			}{{r.Backward, tc.forward}, {r.Rollback, tc.reverse}} {
				d := want.got
				if d.Stored != nil || d.Compatible != (want.reason == "") || want.reason != "" && !slices.ContainsFunc(d.Issues, func(i Issue) bool { return i.Reason == want.reason }) {
					t.Fatalf("want %q, got %+v", want.reason, d)
				}
			}
		})
	}
}

func TestAPIDirectionalStateWitness(t *testing.T) {
	ir := compatibilityModel(t)
	a, err := bindAPI(ir, []byte(deliveryBinding))
	if err != nil {
		t.Fatal(err)
	}
	b, err := bindAPI(ir, []byte(deliveryBinding))
	if err != nil {
		t.Fatal(err)
	}
	b.next["Enabled"]['T'] = "Enabled"
	changed := machinesynth.Compatibility{Witness: &machinesynth.Difference{Events: []string{"Toggle", "Toggle"}, Before: "Paused", After: "Enabled"}}
	for _, tc := range []struct {
		from, to *boundMachine
		old, new string
	}{{a, b, "Paused", "Enabled"}, {b, a, "Enabled", "Paused"}} {
		d, err := compareDirection(tc.from, tc.to, changed, nil)
		if err != nil || d.Compatible || len(d.Issues) != 1 {
			t.Fatalf("unexpected verdict: %+v %v", d, err)
		}
		i := d.Issues[0]
		if i.Reason != "STATE_CHANGED" || i.History == nil || *i.History != "TT" || i.From != tc.old || i.To != tc.new {
			t.Fatalf("incorrect directional witness: %+v", i)
		}
	}
}

func TestAPIPhaseAndAlphabetNarrowing(t *testing.T) {
	a := &boundMachine{api: APIContract{Phases: []string{"Open", "Pending"}}, codes: map[byte]string{'A': "Add", 'P': "Pause"}}
	b := &boundMachine{api: APIContract{Phases: []string{"Open"}}, codes: map[byte]string{'A': "Add"}}
	forward, err := compareDirection(a, b, machinesynth.Compatibility{Witness: &machinesynth.Difference{Events: []string{"Pause"}, Before: "Pending"}}, nil)
	if err != nil || forward.Compatible || len(forward.Issues) != 2 {
		t.Fatalf("missed schema loss: %+v %v", forward, err)
	}
	code, phase := forward.Issues[0], forward.Issues[1]
	if code.Reason != "CODE_REMOVED" || code.History == nil || *code.History != "P" || phase.Reason != "PHASE_REMOVED" || phase.From != "Pending" {
		t.Fatalf("incorrect reasons: %+v", forward.Issues)
	}
	reverse, err := compareDirection(b, a, machinesynth.Compatibility{Compatible: true}, nil)
	if err != nil || !reverse.Compatible || len(reverse.Issues) != 0 {
		t.Fatalf("reversed inclusion: %+v %v", reverse, err)
	}
}
