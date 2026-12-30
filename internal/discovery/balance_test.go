package discovery

import (
	"context"
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/reoring/go4t/internal/symbolic"
	v "github.com/reoring/go4t/verify/discovery"
)

func balanceRequests() *analysis {
	return &analysis{
		Model:  &symbolic.Model{Initial: []int64{math.MaxInt64, -1, 0, 0}},
		Groups: [][]int{{0, 1, 2, 3}},
		Deltas: [][]int64{{1, 1, 0, 0}, {0, -1, 1, 0}, {0, -1, 0, 1}, {0, 0, 1, 0}},
	}
}

func TestBalancesRetry(t *testing.T) {
	a := balanceRequests()
	complete := v.Law{Kind: v.Balance, Terms: terms([]int64{1, -1, 0, -1}), Level: math.MinInt64, Flow: []int64{0, 1, 0, 0}}
	retry := v.Law{Kind: v.Balance, Terms: terms([]int64{1, -1, -1, -1}), Level: math.MinInt64, Flow: []int64{0, 0, 0, -1}}
	want := []v.Law{complete, retry}
	wantHeld := []hypothesis{
		{Law: v.Law{Kind: v.Balance, Terms: terms([]int64{1}), Level: math.MaxInt64, Flow: []int64{1, 0, 0, 0}}, Event: 0, Delta: 1},
		{Law: v.Law{Kind: v.Balance, Terms: terms([]int64{0, 0, 0, 1}), Flow: []int64{0, 0, 1, 0}}, Event: 2, Delta: 1},
		{Law: complete, Event: 1, Delta: 1},
		{Law: retry, Event: 3, Delta: -1},
	}
	w := &v.Work{Limits: v.DefaultLimits()}
	laws, held, err := balances(context.Background(), a, w, true)
	if err != nil || !reflect.DeepEqual(laws, want) || !reflect.DeepEqual(held, wantHeld) {
		t.Fatalf("Retry: laws=%v hypotheses=%v err=%v", laws, held, err)
	}

	// 36 signed ternary directions on two or more fields. Neither the
	// singletons nor another sweep for exceptions should consume fuel.
	w = &v.Work{Limits: v.Limits{Terms: 4, Bound: 1, Candidates: 36}}
	laws, held, err = balances(context.Background(), a, w, false)
	if err != nil || !reflect.DeepEqual(laws, want) || len(held) != 0 || w.Candidates != 36 {
		t.Fatalf("without exceptions: laws=%v hypotheses=%v cost=%d err=%v", laws, held, w.Candidates, err)
	}

	// Even a conserving model admits competing leave-one-event-out stories.
	a.Deltas[3][2] = 0
	w = &v.Work{Limits: v.Limits{Terms: 4, Bound: 1, Candidates: 40}}
	laws, held, err = balances(context.Background(), a, w, true)
	var counts [4]int
	for _, h := range held {
		counts[h.Event]++
	}
	if err != nil || counts != [4]int{3, 3, 3, 0} || slices.ContainsFunc(laws, func(l v.Law) bool { return slices.Equal(l.Terms, retry.Terms) }) {
		t.Fatalf("conserving model: laws=%v exceptions=%v err=%v", laws, counts, err)
	}
}

func TestBalancesPreferSimpleExplanations(t *testing.T) {
	a := balanceRequests()
	a.Deltas[3][2] = 0
	w := &v.Work{Limits: v.DefaultLimits()}
	laws, _, err := balances(context.Background(), a, w, false)
	if err != nil {
		t.Fatal(err)
	}
	var counts [4]int
	for _, l := range laws {
		if len(l.Terms) != 3 {
			t.Fatalf("retained dominated observation: %+v", l)
		}
		for _, term := range l.Terms {
			if term.Coefficient != 1 && term.Coefficient != -1 {
				t.Fatalf("unnecessarily large coefficient: %+v", l)
			}
		}
		for i, x := range l.Flow {
			if x != 0 {
				counts[i]++
			}
		}
	}
	if counts != [4]int{1, 1, 1, 0} {
		t.Fatalf("lost a distinct event explanation: %v", laws)
	}
}

func TestBalancesTransfer(t *testing.T) {
	// A Bool separates the counters. The last Int is constant; the tick is
	// independent and must not displace a two-event flow with its singleton.
	a := &analysis{
		Model:  &symbolic.Model{Initial: []int64{math.MaxInt64, 1, 1, 17, 99}, Allowed: "allowed"},
		Groups: [][]int{{0, 2, 4}, {3}},
		Deltas: [][]int64{{3, 0, 0, 0, 0}, {0, 0, -2, 0, 0}, {-1, 0, 1, 0, 0}, {0, 0, 0, 1, 0}},
	}
	w := &v.Work{Limits: v.Limits{Terms: 5, Bound: 3, Candidates: 27}}
	laws, held, err := balances(context.Background(), a, w, true)
	want := v.Law{Kind: v.Balance, Terms: terms([]int64{1, 0, 1}), Level: math.MinInt64, Flow: []int64{3, -2, 0, 0}}
	tick := v.Law{Kind: v.Balance, Terms: terms([]int64{0, 0, 0, 1}), Level: 17, Flow: []int64{0, 0, 0, 1}}
	if err != nil || !reflect.DeepEqual(laws, []v.Law{want}) || !reflect.DeepEqual(held, []hypothesis{{Law: tick, Event: 3, Delta: 1}}) {
		t.Fatalf("permitted translations: laws=%v hypotheses=%v err=%v", laws, held, err)
	}

	// Guarded step updates are not constant translations, unlike an
	// independent allowed predicate. Do not infer flows from samples.
	a.Deltas = nil
	a.Samples = []sample{{State: a.Initial}, {State: []int64{math.MinInt64 + 2, 1, 1, 17, 99}, Word: []int{0}}}
	laws, held, err = balances(context.Background(), a, w, true)
	if err != nil || len(laws) != 0 || len(held) != 0 {
		t.Fatalf("conditional updates: laws=%v hypotheses=%v err=%v", laws, held, err)
	}
}

func TestBalancesWeighted(t *testing.T) {
	a := &analysis{
		Model:  &symbolic.Model{Initial: []int64{2, 5}},
		Groups: [][]int{{0, 1}},
		Deltas: [][]int64{{3, 0}, {0, -2}, {-3, 2}},
	}
	w := &v.Work{Limits: v.Limits{Terms: 2, Bound: 3, Candidates: 18}}
	laws, _, err := balances(context.Background(), a, w, false)
	want := v.Law{Kind: v.Balance, Terms: terms([]int64{2, 3}), Level: 19, Flow: []int64{6, -6, 0}}
	if err != nil || !reflect.DeepEqual(laws, []v.Law{want}) {
		t.Fatalf("weighted transfer: laws=%v err=%v", laws, err)
	}
	w = &v.Work{Limits: v.Limits{Terms: 2, Bound: 2, Candidates: 8}}
	laws, _, err = balances(context.Background(), a, w, false)
	if err != nil || len(laws) != 0 {
		t.Fatalf("every event changes the observation at bound 2: laws=%v err=%v", laws, err)
	}

	// Here doubling really does erase the first event. The unscaled sum
	// changes by MinInt64 there and is not a one-event explanation.
	a.Deltas = [][]int64{{math.MaxInt64, 1}, {1, 0}, {0, 0}}
	w = &v.Work{Limits: v.Limits{Terms: 2, Bound: 2, Candidates: 8}}
	laws, _, err = balances(context.Background(), a, w, false)
	want = v.Law{Kind: v.Balance, Terms: terms([]int64{2, 2}), Level: 14, Flow: []int64{0, 2, 0}}
	if err != nil || !reflect.DeepEqual(laws, []v.Law{want}) {
		t.Fatalf("even factor changes support: laws=%v err=%v", laws, err)
	}
}

func TestBalancesLimits(t *testing.T) {
	a := balanceRequests()
	w := &v.Work{Limits: v.Limits{Terms: 4, Bound: 1, Candidates: 40}, Candidates: 1}
	laws, held, err := balances(context.Background(), a, w, true)
	if err != v.ErrLimit || w.Candidates != 40 || len(laws) != 0 || len(held) != 0 {
		t.Fatalf("partial minimum: laws=%v hypotheses=%v cost=%d err=%v", laws, held, w.Candidates, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := balances(ctx, a, w, true); err != context.Canceled {
		t.Fatalf("cancelled search: %v", err)
	}
	w = &v.Work{Limits: v.Limits{Terms: 1, Bound: 1, Candidates: 4}}
	laws, held, err = balances(context.Background(), a, w, true)
	if err != nil || len(laws) != 0 || len(held) != 2 || held[0].Event != 0 || held[1].Event != 2 {
		t.Fatalf("singleton exceptions: laws=%v hypotheses=%v err=%v", laws, held, err)
	}
}
