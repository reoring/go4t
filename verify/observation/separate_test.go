package observation

import (
	"math"
	"slices"
	"testing"
)

// Check against every subset, including nonminimal ones. This oracle is only
// for the small, fully priced tables below whose sums fit in uint64.
func observationMinimum(t *testing.T, pairs []Pair, prices map[string]uint64) ([]string, uint64, bool) {
	t.Helper()
	var names, best []string
	for name := range prices {
		names = append(names, name)
	}
	slices.Sort(names)
	var minimum uint64
	found := false
subsets:
	for mask := range 1 << len(names) {
		var set []string
		var sum uint64
		for i, name := range names {
			if mask&(1<<i) != 0 {
				set = append(set, name)
				sum += prices[name]
			}
		}
		for _, p := range pairs {
			if !slices.ContainsFunc(set, func(name string) bool {
				left, l := p.Left[name]
				right, r := p.Right[name]
				return l && r && left != right
			}) {
				continue subsets
			}
		}
		if !found || sum < minimum || sum == minimum && (len(set) < len(best) || len(set) == len(best) && slices.Compare(set, best) < 0) {
			best, minimum, found = set, sum, true
		}
	}
	got, cost, complete, err := separation(pairs, prices, 10000)
	if err != nil || complete != found || cost != minimum || !slices.Equal(got, best) {
		t.Fatalf("prices=%v pairs=%v: got %v/%d/%t err=%v, powerset wants %v/%d/%t", prices, pairs, got, cost, complete, err, best, minimum, found)
	}
	return got, cost, complete
}

func TestObservationTables(t *testing.T) {
	// Every family of differences on three fields, including the empty
	// family and an unexplainable row. Even free one-sided facts cannot help.
	names := []string{"a", "b", "c"}
	tables, covered := 0, 0
	for family := range 1 << 8 {
		var pairs []Pair
		for delta := range 8 {
			if family&(1<<delta) == 0 {
				continue
			}
			left, right := map[string]bool{"leftOnly": true}, map[string]bool{"rightOnly": true}
			for i, name := range names {
				left[name], right[name] = delta&(1<<i) != 0, false
			}
			pairs = append(pairs, Pair{Left: left, Right: right})
		}
		for _, weights := range [][3]uint64{{0, 0, 0}, {0, 1, 1}, {2, 1, 1}, {3, 1, 1}} {
			prices := map[string]uint64{"a": weights[0], "b": weights[1], "c": weights[2], "leftOnly": 0, "rightOnly": 0}
			if _, _, ok := observationMinimum(t, pairs, prices); ok {
				covered++
			}
			tables++
		}
	}
	t.Logf("powerset comparisons=%d covered=%d unexplained=%d", tables, covered, tables-covered)
}

func TestObservationReceiptRetry(t *testing.T) {
	// Synthetic pre-retry contrasts: receipt and retry are cheap proxies
	// for a server-side record until a lost response hides both signals.
	absent := map[string]bool{"receipt": false, "retried": false, "serverLedger": false}
	pairs := []Pair{
		{Left: absent, Right: map[string]bool{"receipt": true, "retried": false, "serverLedger": true}},
		{Left: absent, Right: map[string]bool{"receipt": false, "retried": true, "serverLedger": true}},
	}
	prices := map[string]uint64{"receipt": 1, "retried": 2, "serverLedger": 9}
	cheap, cost, _ := observationMinimum(t, pairs, prices)
	if !slices.Equal(cheap, []string{"receipt", "retried"}) || cost != 3 {
		t.Fatalf("weighted cover: %v/%d", cheap, cost)
	}
	pairs = append(pairs, Pair{Left: absent, Right: map[string]bool{"receipt": false, "retried": false, "serverLedger": true}})
	full, total, _ := observationMinimum(t, pairs, prices)
	if !slices.Equal(full, []string{"serverLedger"}) || total != 9 {
		t.Fatalf("lost response: %v/%d", full, total)
	}
	t.Logf("receipt/retry pairs=%d minimum=%v cost=%d; with lost response pairs=%d minimum=%v cost=%d", len(pairs)-1, cheap, cost, len(pairs), full, total)
}

func TestObservationLimits(t *testing.T) {
	pairs := []Pair{{Left: map[string]bool{"a": true, "b": true}, Right: map[string]bool{"a": false, "b": false}}}
	prices := map[string]uint64{"a": 1, "b": 0}
	// Two reads, one set, two extensions, then two prices. At six the
	// provisional winner is affordable to inspect but the optimum isn't.
	for _, budget := range []int{0, 1, 6} {
		if fields, cost, ok, err := separation(pairs, prices, budget); fields != nil || cost != 0 || ok || err != nil {
			t.Fatalf("cutoff %d leaked %v/%d/%t err=%v", budget, fields, cost, ok, err)
		}
	}
	if fields, cost, ok, err := separation(pairs, prices, 7); !slices.Equal(fields, []string{"b"}) || cost != 0 || !ok || err != nil {
		t.Fatalf("exact budget: %v/%d/%t err=%v", fields, cost, ok, err)
	}
	invalid := func(costs map[string]uint64, budget int) {
		t.Helper()
		if fields, cost, ok, err := separation(pairs, costs, budget); err == nil || ok || fields != nil || cost != 0 {
			t.Fatalf("prices=%v budget=%d: %v/%d/%t err=%v", costs, budget, fields, cost, ok, err)
		}
	}
	invalid(prices, -1)
	invalid(map[string]uint64{"a": 0}, 100)
	pairs = append(pairs, Pair{Left: map[string]bool{"a": true, "c": true}, Right: map[string]bool{"a": false, "c": false}})
	// Even a later overflowing alternative must not leak an earlier result.
	invalid(map[string]uint64{"a": 0, "b": math.MaxUint64, "c": 1}, 100)
	observationMinimum(t, pairs, map[string]uint64{"a": math.MaxUint64, "b": 0, "c": 0})
}

func separation(pairs []Pair, prices map[string]uint64, budget int) ([]string, uint64, bool, error) {
	out, err := Separate(pairs, prices, budget)
	return out.Fields, out.Cost, out.Complete, err
}
