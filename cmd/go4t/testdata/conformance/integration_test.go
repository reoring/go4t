package conformance

import (
	"slices"
	"testing"
)

// The comparison oracle stays frozen across discovery, shrinking and
// refinement. A newly discovered fact cannot authorize the wrong target.
func TestHistoryIntegration(t *testing.T) {
	contrasts := historyContrasts(t)
	if len(contrasts) < 2 {
		t.Fatal("need multiple histories for refinement")
	}
	options := suggest(contrasts)
	if len(options) == 0 {
		t.Fatal("no fact separates the observed histories")
	}
	for _, facts := range options {
		hitsAll := func(skip string) bool {
			for _, c := range contrasts {
				if !slices.ContainsFunc(facts, func(name string) bool {
					x, ok := c.BeforeLeft[name]
					y, other := c.BeforeRight[name]
					return name != skip && ok && other && x != y
				}) {
					return false
				}
			}
			return true
		}
		if !hitsAll("") {
			t.Fatalf("%v fails to separate these histories", facts)
		}
		for _, name := range facts {
			if hitsAll(name) {
				t.Fatalf("redundant suggestion %s in %v", name, facts)
			}
		}
	}
	t.Logf("%d contrast pairs: %v", len(contrasts), options)
	for _, c := range contrasts {
		good := append(slices.Clone(c.Left), c.Suffix...)
		bad := append(slices.Clone(c.Right), c.Suffix...)
		if got := historyProbe(good); got.Outcome != Matched {
			t.Fatalf("control %v: %+v", good, got)
		}
		original := historyProbe(bad)
		if original.Outcome != Diverged || original.Difference != c.Difference {
			t.Fatalf("contrast %v: %+v", bad, original)
		}
		// Add valid restart noise before any grant, not after regrant:
		// restarting at that later point refreshes the stale cache.
		noisy := slices.Concat([]string{"restart", "restart", "restart"}, bad)
		short, calls, minimal := shrink(noisy, historyProbe, 512)
		if !minimal || len(short) >= len(noisy) {
			t.Fatalf("no confirmed minimum for %v", bad)
		}
		if got := historyProbe(short); got.Outcome != Diverged || got.Difference != original.Difference {
			t.Fatalf("different failure: %+v", got)
		}
		for i := range short {
			candidate := slices.Delete(slices.Clone(short), i, i+1)
			got := historyProbe(candidate)
			if got.Outcome == Diverged && got.Difference == original.Difference {
				t.Fatalf("%v still fails with element %d removed", short, i)
			}
		}
		if fixed := historyRun(&historyAdapter{}, short); fixed.Outcome != Matched {
			t.Fatalf("guarded receiver fails shrunk control: %+v", fixed)
		}
		t.Logf("%v -> %v (%d probes, one-minimal): %s/%s", noisy, short, calls, c.Difference.Kind, c.Difference.Field)
	}
}
