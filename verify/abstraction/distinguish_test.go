package abstraction

import (
	"context"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
	c "github.com/reoring/go4t/verify/conformance"
)

// On the four reachable states Probe is available only from 2. The loaded
// certificate chooses Jump, then a shared suffix of Loops, then Probe. Next
// distinguishes the remaining pair 1,3. A direct, shorter test can exist.
func certificateFork(t *testing.T, depth int, change string) *CheckedModel {
	t.Helper()
	m := Model[int]{
		Events: []string{"Next", "Jump", "Loop", "Probe"},
		Allowed: func(s, e int) bool {
			if e == 3 {
				return s == 2
			}
			return !(change == "refusal" && s == 1 && e == 1)
		},
		Step: func(s, e int) int {
			switch e {
			case 0:
				return min(3, s+1)
			case 1:
				return 2 + s%2
			default:
				return s
			}
		},
		Label: func(s int) StateLabel {
			return StateLabel{Safety: []bool{change == "initial" && s == 0 || (change == "arrival" || change == "both") && s == 2}}
		},
		Output: func(s, e, next int) TransitionOutput {
			if change == "both" && s == 0 && e == 1 || change == "loop" && s == 2 && e == 2 {
				return TransitionOutput{Marks: []c.Mark{{Kind: c.Effect, Name: "Record"}}}
			}
			return TransitionOutput{}
		},
	}
	ctx, l := context.Background(), Limits{Depth: -1}
	built := Build(ctx, m, Plan{Invariants: []string{"safe"}}, l)
	if built.Verdict != verify.Exhaustive || built.Counts.Classes != 4 {
		t.Fatalf("fork: %+v", built)
	}
	tests := make([]Predicate, depth+3)
	tests[0] = Predicate{Kind: "output", Event: 3, Output: &TransitionOutput{}}
	for i := 1; i <= depth; i++ {
		tests[i] = Predicate{Kind: "pre", Event: 2, Child: i - 1}
	}
	tests[depth+1] = Predicate{Kind: "pre", Event: 1, Child: depth}
	tests[depth+2] = Predicate{Kind: "pre", Event: 0, Child: 0}
	built.Artifact.Certificate.Tests = tests
	v := Validate(ctx, m, *built.Artifact, l)
	if v.Checked == nil {
		t.Fatalf("loaded fork: %+v", v)
	}
	return v.Checked
}

func TestDistinguishReplaysFirstDifference(t *testing.T) {
	for _, tc := range []struct {
		change, kind string
		word         []string
	}{
		{"initial", "state", []string{}},
		{"refusal", "allowed", []string{"Jump"}},
		{"both", "output", []string{"Jump"}}, // output precedes destination label
		{"arrival", "state", []string{"Jump"}},
		{"loop", "output", []string{"Jump", "Loop"}},
	} {
		checked := certificateFork(t, 2, tc.change)
		got := Distinguish(context.Background(), checked, 0, 1, Limits{})
		if got.Verdict != verify.Counterexample || got.Kind != tc.kind || got.Events == nil || !slices.Equal(got.Events, tc.word) {
			t.Errorf("%s: %+v", tc.change, got)
		}
	}
}

func TestDistinguishDeepDAG(t *testing.T) {
	const depth = 16384
	checked := certificateFork(t, depth, "")
	ctx := context.Background()
	got := Distinguish(ctx, checked, 1, 0, Limits{Certificate: 4 * (depth + 3)})
	if got.Verdict != verify.Counterexample || got.Kind != "allowed" || len(got.Events) != depth+2 || got.Events[0] != "Jump" || got.Events[depth+1] != "Probe" {
		t.Fatalf("deep contrast: %s %s, %d events: %s", got.Verdict, got.Kind, len(got.Events), got.Reason)
	}
	for i, e := range got.Events[1 : depth+1] {
		if e != "Loop" {
			t.Fatalf("suffix[%d] = %q", i, e)
		}
	}
	for _, pair := range [][2]int{{-1, 0}, {0, 4}, {1, 1}} {
		if got := Distinguish(ctx, checked, pair[0], pair[1], Limits{}); got.Verdict != verify.Unsupported {
			t.Errorf("invalid pair %v: %s", pair, got.Verdict)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if got := Distinguish(cancelled, checked, 0, 1, Limits{}); got.Verdict != verify.Bounded || got.Events != nil {
		t.Fatalf("cancelled contrast: %s, %d events", got.Verdict, len(got.Events))
	}
}
