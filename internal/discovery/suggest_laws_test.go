package discovery

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestAdvisorRechecksEachVariant(t *testing.T) {
	const src = `package seats
 type State = {free: Int, used: Int}
 type Event = Move | Retry
 func initial() State { State(7, 0) }
 func step(s State, e Event) State {
   match e {
     Move => s{free: s.free - 1, used: s.used + 1}
     Retry => s
   }
 }
`
	base := map[string][]byte{"model.gt": []byte(src)}
	changed := map[string][]byte{"model.gt": []byte(strings.Replace(src, "Retry => s", "Retry => s{used: s.used + 1}", 1))}
	var a Advisor
	ctx := context.Background()
	lost, err := a.Suggest(ctx, base, changed, "tool-1")
	if err != nil || lost.Verdict != "LOST" || len(lost.Candidates) == 0 {
		t.Fatalf("loss %+v: %v", lost, err)
	}
	for _, c := range lost.Candidates {
		if c.Witness == nil || !slices.Equal(c.Witness.Events, []string{"Retry"}) {
			t.Fatalf("unconfirmed candidate: %+v", c)
		}
	}
	preserved, err := a.Suggest(ctx, base, base, "tool-1")
	if err != nil || preserved.Verdict != "PRESERVED" || preserved.Baseline != lost.Baseline || len(preserved.Candidates) != 0 {
		t.Fatalf("reused prior violation: %+v %v", preserved, err)
	}
	// Changing the input buffer in place must not implicitly change a cached proof.
	base["model.gt"][strings.Index(src, "7, 0")] = '8'
	newBase, err := a.Suggest(ctx, base, base, "tool-1")
	if err != nil || newBase.Verdict != "PRESERVED" || newBase.Baseline == lost.Baseline || len(newBase.Candidates) != 0 {
		t.Fatalf("stale proof: %+v %v", newBase, err)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	cut, err := a.Suggest(stopped, base, changed, "tool-1")
	if err != nil || cut.Verdict != "BOUNDED" || len(cut.Candidates) != 0 {
		t.Fatalf("canceled: %+v %v", cut, err)
	}
}
