package discovery

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/reoring/go4t/internal/symbolic"
	v "github.com/reoring/go4t/verify/discovery"
)

func TestInspectReplay(t *testing.T) {
	const source = `package machine

type Event = Hold | Enter | Leave | Tick | Denied
type Phase = Idle | Live | Done deriving Eq
type State = Cell{phase: Phase, units: Int, total: Int, ready: Bool}
func initial() State { Cell(Idle, 9223372036854775807, 0, false) }
func permitted(s State, e Event) Bool {
  match e {
    Hold => true
    Enter => s.phase == Idle
    Leave | Tick => s.phase == Live
    Denied => false
  }
}
func step(s State, e Event) State {
  match e {
    Hold => s
    Enter => s{phase: Live, total: 7, ready: true}
    Leave => s{phase: Done, total: 8, ready: false}
    Tick => s{units: s.units + 1}
    Denied => s{phase: Done, units: 0, ready: true}
  }
}
`
	ctx := context.Background()
	m, err := symbolic.LoadTransitions(ctx, map[string][]byte{"machine.gt": []byte(source)}, "test", "permitted")
	if err != nil {
		t.Fatal(err)
	}
	var driver symbolic.Replayer
	opens := 0
	open := func() (symbolic.Replayer, error) {
		opens++
		if driver == nil {
			r, err := m.OpenReplay(ctx)
			if err != nil {
				return nil, err
			}
			driver = r
			t.Cleanup(r.Close)
		}
		return driver, nil
	}
	start := sample{State: m.Initial}
	live := sample{State: []int64{1, math.MaxInt64, 7, 1}, Word: []int{1}}
	a := &analysis{Model: m, Samples: []sample{start, live}}
	units := []v.Term{{Field: 1, Coefficient: 1}}
	total := []v.Term{{Field: 2, Coefficient: 1}}
	guard := []v.Literal{{Field: 0, Value: 1}, {Field: 3, Value: 1}}
	run := func(t *testing.T, input *analysis, l v.Law) (reach, *witness) {
		t.Helper()
		seen, bad, err := inspect(ctx, input, l, &v.Work{Limits: v.DefaultLimits()}, open)
		if err != nil {
			t.Fatal(err)
		}
		return seen, bad
	}
	want := func(t *testing.T, p *witness, before, after int64, events ...string) {
		t.Helper()
		if p == nil || p.Events == nil || !slices.Equal(p.Events, events) || p.Before != before || p.After != after {
			t.Fatalf("want %v: %d -> %d, got %+v", events, before, after, p)
		}
	}
	t.Run("disabled words and wrapping increments need no driver", func(t *testing.T) {
		prior := opens
		hints := &analysis{Model: m, Samples: []sample{start, live,
			{State: []int64{1, math.MinInt64, 7, 1}, Word: []int{1, 3}},
			{State: []int64{2, 0, 0, 1}, Word: []int{4}}, // impossible hint
		}}
		_, bad := run(t, hints, v.Law{Kind: v.Balance, Terms: units, Level: math.MaxInt64, Flow: []int64{0, 0, 0, 1, 0}})
		if bad != nil {
			t.Fatalf("spurious balance loss: %+v", bad)
		}
		seen, bad := run(t, hints, v.Law{Kind: v.Guarded, Terms: total, Guard: []v.Literal{{Field: 0, Value: 2}, {Field: 3, Value: 1}}})
		if seen != (reach{}) || bad != nil || opens != prior {
			t.Fatalf("disabled guard: %+v, %+v, opens %d", seen, bad, opens-prior)
		}
	})
	t.Run("entry and self-loop but not exit", func(t *testing.T) {
		prior := opens
		seen, bad := run(t, a, v.Law{Kind: v.Guarded, Terms: total, Level: 7, Guard: guard})
		if bad != nil || opens != prior+1 {
			t.Fatalf("loss %+v, opens %d", bad, opens-prior)
		}
		want(t, seen.Active, 0, 7, "Enter")
		want(t, seen.Entry, 0, 7, "Enter")
		want(t, seen.Stay, 7, 7, "Enter", "Hold")
	})
	t.Run("initial activity is not an entry", func(t *testing.T) {
		seen, bad := run(t, a, v.Law{Kind: v.Guarded, Terms: total, Guard: []v.Literal{{Field: 0, Value: 0}}})
		if bad != nil || seen.Entry != nil {
			t.Fatalf("unexpected entry %+v or violation %+v", seen.Entry, bad)
		}
		want(t, seen.Active, 0, 0)
		want(t, seen.Stay, 0, 0, "Hold")
	})
	t.Run("initial and guarded entry loss", func(t *testing.T) {
		_, bad := run(t, a, v.Law{Kind: v.Balance, Terms: units, Flow: []int64{0, 0, 0, 1, 0}})
		want(t, bad, 0, math.MaxInt64)
		_, bad = run(t, a, v.Law{Kind: v.Guarded, Terms: total, Level: 8, Guard: guard})
		want(t, bad, 0, 7, "Enter")
	})
	t.Run("first bad prefix before inactive endpoint", func(t *testing.T) {
		path := &analysis{Model: m, Samples: []sample{start,
			{State: []int64{2, math.MinInt64, 8, 0}, Word: []int{1, 3, 2}},
		}}
		seen, bad := run(t, path, v.Law{Kind: v.Guarded, Terms: units, Level: math.MaxInt64, Guard: guard})
		want(t, bad, math.MaxInt64, math.MinInt64, "Enter", "Tick")
		want(t, seen.Stay, math.MaxInt64, math.MinInt64, "Enter", "Tick")
	})
	t.Run("one step beyond samples", func(t *testing.T) {
		for _, kind := range []string{v.Conservation, v.Affine} {
			_, bad := run(t, a, v.Law{Kind: kind, Terms: units, Level: math.MaxInt64})
			want(t, bad, math.MaxInt64, math.MinInt64, "Enter", "Tick")
		}
		_, bad := run(t, a, v.Law{Kind: v.Modular, Terms: []v.Term{{Field: 1, Coefficient: math.MinInt64}}, Level: math.MinInt64})
		want(t, bad, math.MinInt64, 0, "Enter", "Tick")
		_, bad = run(t, a, v.Law{Kind: v.Balance, Terms: total, Flow: []int64{0, 7, 0, 0, 0}})
		want(t, bad, 7, 8, "Enter", "Leave")
	})
	t.Run("concrete refusal overrides search", func(t *testing.T) {
		// An inconsistent search permission must not manufacture a loss.
		changed := *m
		changed.Permit = slices.Clone(m.Permit)
		changed.Permit[4] = m.Permit[0]
		hints := &analysis{Model: &changed, Samples: []sample{start}}
		l := v.Law{Kind: v.Conservation, Terms: units, Level: math.MaxInt64}
		_, bad, err := inspect(ctx, hints, l, &v.Work{Limits: v.DefaultLimits()}, open)
		if err == nil || bad != nil {
			t.Fatalf("denied event: %+v, %v", bad, err)
		}
	})
	t.Run("cumulative search and confirmation cost", func(t *testing.T) {
		l := v.Law{Kind: v.Balance, Terms: units, Level: math.MaxInt64, Flow: []int64{1, 0, 0, 1, 0}}
		w := &v.Work{Limits: v.Limits{Steps: 3}}
		_, bad, err := inspect(ctx, a, l, w, open)
		if err != nil {
			t.Fatal(err)
		}
		want(t, bad, math.MaxInt64, math.MaxInt64, "Hold")
		_, bad, err = inspect(ctx, a, l, w, open)
		if !errors.Is(err, v.ErrLimit) || bad != nil || w.Steps != 3 {
			t.Fatalf("cutoff: %+v, %v, steps %d", bad, err, w.Steps)
		}
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		_, bad, err = inspect(cancelled, a, l, w, open)
		if !errors.Is(err, context.Canceled) || bad != nil {
			t.Fatalf("canceled: %+v, %v", bad, err)
		}
	})
}
