package replay_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/reoring/go4t/replay"
)

func ExampleSuggest() {
	facts := func(grant int, restarted bool) map[string]bool {
		return map[string]bool{"hasGrant": grant != 0, "issuedAtTwo": grant == 2, "restarted": restarted}
	}
	pairs := []replay.Contrast{
		{BeforeLeft: facts(0, false), BeforeRight: facts(1, true)},
		{BeforeLeft: facts(1, false), BeforeRight: facts(2, true)},
	}
	fmt.Println(replay.Suggest(pairs, 100).Alternatives)
	// Held out: both restarted, but one restored the old grant. Restart
	// alone only separated the training sample. Still check the target!
	pairs = append(pairs, replay.Contrast{BeforeLeft: facts(1, true), BeforeRight: facts(2, true)})
	fmt.Println(replay.Suggest(pairs, 100).Alternatives)
	// Output:
	// [[hasGrant issuedAtTwo] [restarted]]
	// [[hasGrant issuedAtTwo] [issuedAtTwo restarted]]
}

func TestSuggestBudget(t *testing.T) {
	pairs := []replay.Contrast{
		{BeforeLeft: map[string]bool{"a": true, "b": true}, BeforeRight: map[string]bool{"a": false, "b": false}},
		{BeforeLeft: map[string]bool{"c": true, "d": true}, BeforeRight: map[string]bool{"c": false, "d": false}},
	}
	full := replay.Suggest(pairs, 100)
	if full.Bounded || len(full.Alternatives) != 4 {
		t.Fatalf("disjoint alternatives: %+v", full)
	}
	for _, budget := range []int{0, full.Work - 1} {
		if got := replay.Suggest(pairs, budget); !got.Bounded || got.Work != budget || got.Alternatives != nil {
			t.Fatalf("partial frontier escaped at budget %d: %+v", budget, got)
		}
	}
}

func TestSuggestMinimalAlternatives(t *testing.T) {
	// Independent powerset oracle, including uncovered and empty families.
	// The one-sided facts would be false separators if unknown meant false.
	names := []string{"a", "b", "c"}
	const subsets = 8
	for family := range 1 << subsets {
		var pairs []replay.Contrast
		for edge := range subsets {
			if family&(1<<edge) == 0 {
				continue
			}
			left, right := map[string]bool{"leftOnly": true}, map[string]bool{"rightOnly": true}
			for i, name := range names {
				left[name], right[name] = false, edge&(1<<i) != 0
			}
			pairs = append(pairs, replay.Contrast{BeforeLeft: left, BeforeRight: right})
		}
		hits := func(mask int) bool {
			for edge := range subsets {
				if family&(1<<edge) != 0 && edge&mask == 0 {
					return false
				}
			}
			return true
		}
		var want [][]string
	masks:
		for mask := range subsets {
			if !hits(mask) {
				continue
			}
			var set []string
			for i, name := range names {
				if mask&(1<<i) != 0 {
					if hits(mask &^ (1 << i)) {
						continue masks
					}
					set = append(set, name)
				}
			}
			want = append(want, set)
		}
		slices.SortFunc(want, slices.Compare[[]string])
		for range 2 {
			got := replay.Suggest(pairs, 1000)
			if got.Bounded || !slices.EqualFunc(got.Alternatives, want, slices.Equal[[]string]) {
				t.Fatalf("family %08b: got %+v, want %v", family, got, want)
			}
			slices.Reverse(pairs)
		}
	}
}
