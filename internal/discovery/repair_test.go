package discovery

import (
	"context"
	"math"
	"slices"
	"testing"

	"github.com/reoring/go4t/internal/symbolic"
	v "github.com/reoring/go4t/verify/discovery"
)

func repairRetry() (*analysis, v.Law) {
	a := &analysis{
		Model: &symbolic.Model{
			Fields: []symbolic.Field{
				{Name: "issued", Type: "Int"}, {Name: "active", Type: "Bool"},
				{Name: "pending", Type: "Int"}, {Name: "completed", Type: "Int"},
				{Name: "cancelled", Type: "Int"}, {Name: "noise", Type: "Int"},
			},
			Initial: []int64{9, 1, 2, 3, 0, 0},
			Events:  []string{"Issue", "Retry", "Complete", "Cancel"},
		},
		Ints: []int{0, 2, 3, 4, 5},
		Deltas: [][]int64{
			{1, 0, 1, 0, 0, 1},
			{0, 0, 0, 1, 0, 0},
			{0, 0, -1, 1, 0, 0},
			{0, 0, -1, 0, 1, 0},
		},
	}
	return a, v.Law{Kind: v.Conservation, Level: 4, Terms: []v.Term{
		{Field: 0, Coefficient: 1}, {Field: 2, Coefficient: -1},
		{Field: 3, Coefficient: -1}, {Field: 4, Coefficient: -1},
	}}
}

func TestRepairRetry(t *testing.T) {
	a, law := repairRetry()
	w := &v.Work{Limits: v.DefaultLimits()}
	got, err := suggest(context.Background(), a, []v.Law{law}, 1, w)
	want := []repair{{"Retry", "issued", 1}, {"Retry", "pending", -1}, {"Retry", "completed", -1}, {"Retry", "cancelled", -1}}
	if err != nil || !slices.Equal(got, want) || w.Candidates != 2*len(a.Ints) {
		t.Fatalf("suggest = %v, %v (%d trials); want %v", got, err, w.Candidates, want)
	}
	if !slices.Equal(a.Deltas[1], []int64{0, 0, 0, 1, 0, 0}) {
		t.Fatalf("suggest applied a change: %v", a.Deltas[1])
	}

	// The first independent equation was also broken. The second still
	// holds, and rules out changing any of the other three counters.
	law.Kind = v.Affine
	for _, extra := range []v.Law{
		{Kind: v.Balance, Terms: []v.Term{{Field: 3, Coefficient: 1}}, Level: 3, Flow: []int64{0, 0, 1, 0}},
		{Kind: v.Balance, Terms: []v.Term{{Field: 0, Coefficient: 1}, {Field: 2, Coefficient: -1}, {Field: 4, Coefficient: -1}}, Level: 7, Flow: []int64{0, 0, 1, 0}},
	} {
		got, err := suggest(context.Background(), a, []v.Law{law, extra}, 1, w)
		if err != nil || !slices.Equal(got, []repair{{"Retry", "completed", -1}}) {
			t.Fatalf("with %v: got %v, %v", extra, got, err)
		}
	}
}

func TestRepairRequiresSingleEventLoss(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*analysis)
	}{
		{"already preserved", func(a *analysis) { a.Deltas[1][3] = 0 }},
		{"another loss", func(a *analysis) { a.Deltas[3][4]++ }},
		{"changed level", func(a *analysis) { a.Initial[0]++ }},
		{"restricted", func(a *analysis) { a.Allowed = "allowed" }},
		{"nonconstant", func(a *analysis) { a.Deltas = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, law := repairRetry()
			tc.edit(a)
			got, err := suggest(context.Background(), a, []v.Law{law}, 1, &v.Work{Limits: v.DefaultLimits()})
			if err != nil || len(got) != 0 {
				t.Fatalf("suggest = %v, %v", got, err)
			}
		})
	}
}

func TestRepairDoesNotDropClaims(t *testing.T) {
	a, law := repairRetry()
	issued := []v.Term{{Field: 0, Coefficient: 1}}
	for _, extra := range []v.Law{
		{Kind: v.Guarded, Terms: law.Terms, Level: 4, Guard: []v.Literal{{Field: 1, Value: 1}}},
		{Kind: "unknown", Terms: law.Terms, Level: 4},
		{Kind: v.Conservation, Terms: []v.Term{{Field: 1, Coefficient: 1}}, Level: 1},
		{Kind: v.Balance, Terms: issued, Level: 9, Flow: []int64{1, 0}},
		{Kind: v.Balance, Terms: issued, Level: 8, Flow: []int64{1, 0, 0, 0}},
		{Kind: v.Balance, Terms: issued, Level: 9, Flow: []int64{1, 0, 0, -1}},
	} {
		got, err := suggest(context.Background(), a, []v.Law{law, extra}, 1, &v.Work{Limits: v.DefaultLimits()})
		if err != nil || len(got) != 0 {
			t.Fatalf("with %v: got %v, %v", extra, got, err)
		}
	}
}

func TestRepairWrappingEquationsButRepresentableEdits(t *testing.T) {
	a := &analysis{
		Model: &symbolic.Model{Fields: []symbolic.Field{{Name: "x", Type: "Int"}}, Events: []string{"Move", "Other"}, Initial: []int64{2}},
		Ints:  []int{0}, Deltas: [][]int64{{1}, {2}},
	}
	w := &v.Work{Limits: v.DefaultLimits()}
	law := v.Law{Kind: v.Modular, Terms: []v.Term{{Field: 0, Coefficient: math.MinInt64}}}
	got, err := suggest(context.Background(), a, []v.Law{law}, 0, w)
	if err != nil || !slices.Equal(got, []repair{{"Move", "x", -1}, {"Move", "x", 1}}) {
		t.Fatalf("both 0 and 2 are even: got %v, %v", got, err)
	}
	for _, tc := range []struct {
		delta, flow int64
		want        []repair
	}{
		{math.MinInt64, math.MaxInt64, nil},
		{math.MaxInt64, math.MinInt64, nil},
		{math.MinInt64, math.MinInt64 + 1, []repair{{"Move", "x", 1}}},
		{math.MaxInt64, math.MaxInt64 - 1, []repair{{"Move", "x", -1}}},
	} {
		a.Deltas[0][0] = tc.delta
		flow := v.Law{Kind: v.Balance, Terms: []v.Term{{Field: 0, Coefficient: 1}}, Level: 2, Flow: []int64{tc.flow, 2}}
		got, err := suggest(context.Background(), a, []v.Law{flow}, 0, w)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Fatalf("%d -> %d: got %v, %v", tc.delta, tc.flow, got, err)
		}
	}
}

func TestRepairCutoffDiscardsPartialResults(t *testing.T) {
	a, law := repairRetry()
	w := &v.Work{Limits: v.Limits{Candidates: 5}, Candidates: 2}
	got, err := suggest(context.Background(), a, []v.Law{law}, 1, w)
	if err != v.ErrLimit || len(got) != 0 || w.Candidates != 5 {
		t.Fatalf("cutoff = %v, %v (%d trials)", got, err, w.Candidates)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := suggest(ctx, a, []v.Law{law}, 1, w); err != context.Canceled || len(got) != 0 {
		t.Fatalf("canceled = %v, %v", got, err)
	}
}
