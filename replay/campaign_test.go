package replay_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/property"
	"github.com/reoring/go4t/verify/reach"
	"github.com/reoring/go4t/verify/simulation"
)

// Exercise the public APIs together. Only input amounts, fault choices and
// scheduling decisions come from the tape; replies come from the new ledger.
func TestSimulationGeneratedCharges(t *testing.T) {
	amount := property.Int("request.amount", 0)
	faults := []string{"normal", "lost-request", "lost-reply", "duplicate"}
	for _, broken := range []bool{false, true} {
		subject := fmt.Sprintf("ledger:broken=%t", broken)
		p, err := reach.NewPlan(subject, reach.Site[int64]{Name: "once", Kind: reach.Always, Check: func(delta int64) bool { return delta == 0 }})
		if err != nil {
			t.Fatal(err)
		}
		tracker := p.Sample("payments")
		var counts [4]int
		for i := range int64(32) {
			var selected int
			trial := func(tape *decision.Tape) ([]simulation.Tick, int64, error) {
				bits, err := amount.Draw(tape, 42, i)
				if err != nil {
					return nil, 0, err
				}
				selected, err = tape.Choose("request.route", faults)
				if err != nil {
					return nil, 0, err
				}
				units := int64(1 + uint64(bits)%20)
				payment := ledgerOp{"Commit", "campaign", units}
				path := []ledgerStep{
					{op: ledgerOp{"Reserve", "campaign", 0}},
					{op: payment, route: simulation.Route{DropRequest: selected == 1, DropReply: selected == 2, Duplicate: selected == 3}},
					{op: payment},
					{op: ledgerOp{name: "Balance"}},
				}
				ticks, observed, err := ledgerTrial(path, broken)(tape)
				if err != nil {
					return nil, 0, err
				}
				if len(observed.calls) != 4 || observed.calls[3].Output == nil {
					t.Fatalf("missing readback: %+v", observed)
				}
				return ticks, *observed.calls[3].Output - (100 - units), nil
			}
			tape := decision.Generate(uint64(i), nil)
			ticks, delta, err := trial(tape)
			if err != nil || tape.Finish() != nil {
				t.Fatal(err, tape.Finish())
			}
			w := decision.Witness{Subject: subject, Protocol: "one-charge/v1", Choices: tape.Entries()}
			if err := simulation.CheckReplay(w, subject, w.Protocol, ticks, delta, trial, func(a, b int64) bool { return a == b }); err != nil {
				t.Fatal(err)
			}
			counts[selected]++
			tracker.Observe(delta)
		}
		r, err := p.Merge(tracker)
		if err != nil {
			t.Fatal(err)
		}
		s := r.Sites["once"]
		if slices.Contains(counts[:], 0) || s.Checks != 32 || !broken && (s.Status != reach.Tested || s.Hits != 32) || broken && (s.Status != reach.Violated || s.Hits != uint64(counts[1])) {
			t.Fatalf("broken=%t routes=%v site=%+v", broken, counts, s)
		}
		if r.Traversal != verify.Tested {
			t.Fatalf("sampled observations reported as %s", r.Traversal)
		}
		t.Logf("broken=%t routes=%v, exactly-once %d/%d, %s", broken, counts, s.Hits, s.Checks, s.Status)
	}
}
