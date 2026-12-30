package discovery

import (
	"context"
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/symbolic"
	v "github.com/reoring/go4t/verify/discovery"
)

func affineModel(t *testing.T, src string) *analysis {
	t.Helper()
	ctx := context.Background()
	m, err := symbolic.LoadTransitions(ctx, map[string][]byte{"model.gt": []byte(src)}, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	a, err := analyze(ctx, m, &v.Work{Limits: v.DefaultLimits()})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// The extra counters move with the copy, in the same connected group. The
// Bool interrupts the Int indices; all assignments read the old state.
const affineCopy = `package records
type Event = A | B | C
type State = {p: Int, flag: Bool, q: Int, r: Int, u: Int, v: Int, w: Int, z: Int}
func initial() State { State(0, false, 7, 9223372036854775807, 0, 0, 0, 0) }
func step(s State, e Event) State {
  match e {
    A => State(s.r, !s.flag, 7 + s.r * 2, s.r + 1, s.u + 1, s.v + 1, s.w + 1, s.z + 1)
    B => s{p: s.p + 1, q: 9 + 2 * s.p}
    C => s{p: 0, q: 7, r: 0}
  }
}
`

func TestAffineCopyResetWrap(t *testing.T) {
	a := affineModel(t, affineCopy)
	w := &v.Work{Limits: v.Limits{Terms: 2, Bound: 2, Candidates: 8}}
	got, err := affine(context.Background(), a, w)
	want := v.Law{Kind: v.Affine, Terms: []v.Term{{Field: 0, Coefficient: 2}, {Field: 2, Coefficient: -1}}, Level: -7}
	if err != nil || !reflect.DeepEqual(got, []v.Law{want}) {
		t.Fatalf("copy/reset: %v, %v", got, err)
	}
	for _, s := range a.Samples {
		if slices.Equal(s.Word, []int{0, 1}) {
			if s.State[0] != math.MinInt64 || s.State[3] != math.MinInt64 || got[0].Measure(s.State) != -7 {
				t.Fatalf("wrong level at signed boundary: %v", s.State)
			}
			return
		}
	}
	t.Fatal("missing boundary sample")
}

func TestAffineRejectsSampleCoincidence(t *testing.T) {
	// B reads zero at entry. A depth-one sample filter alone would miss
	// this changed slope, which violates the level after A followed by B.
	a := affineModel(t, strings.Replace(affineCopy, "9 + 2", "9 + 3", 1))
	a.Samples = slices.DeleteFunc(a.Samples, func(s sample) bool { return len(s.Word) > 1 })
	got, err := affine(context.Background(), a, &v.Work{Limits: v.DefaultLimits()})
	if err != nil || len(got) != 0 {
		t.Fatalf("accepted accidental sample fit: %v, %v", got, err)
	}
}

func TestAffineLinearInductiveLevel(t *testing.T) {
	// Double preserves the level but does not establish it off-level.
	a := affineModel(t, `package plane
type Event = Left | Up | Double
type State = {x: Int, y: Int, z: Int}
func initial() State { State(0, 5, 0) }
func step(s State, e Event) State {
  match e {
    Left => State(s.x - 1, 6 + 3 * s.z - s.x, s.z)
    Up => State(s.x, 8 + 3 * s.z - s.x, s.z + 1)
    Double => State(2 * s.x, 2 * s.y - 5, 2 * s.z)
  }
}
`)
	want := v.Law{Kind: v.Affine, Terms: terms([]int64{1, 1, -3}), Level: 5}
	limits := v.DefaultLimits()
	got, err := affine(context.Background(), a, &v.Work{Limits: limits})
	if err != nil || !reflect.DeepEqual(got, []v.Law{want}) {
		t.Fatalf("linear link: %v, %v", got, err)
	}
	for _, limit := range []v.Limits{{Terms: 2, Bound: 3, Candidates: 64}, {Terms: 3, Bound: 2, Candidates: 64}} {
		got, err = affine(context.Background(), a, &v.Work{Limits: limit})
		if err != nil || len(got) != 0 {
			t.Fatalf("exceeded %+v: %v, %v", limit, got, err)
		}
	}
}

func TestAffineCopiedOffsetIncludesTranslation(t *testing.T) {
	a := affineModel(t, `package copying
type Event = Swap
type State = {x: Int, y: Int, z: Int}
func initial() State { State(0, 0, 0) }
func step(s State, e Event) State { State(s.y, s.x + 1, s.z - 1) }
`)
	got, err := affine(context.Background(), a, &v.Work{Limits: v.DefaultLimits()})
	want := v.Law{Kind: v.Affine, Terms: terms([]int64{1, 1, 1})}
	if err != nil || !reflect.DeepEqual(got, []v.Law{want}) {
		t.Fatalf("missing compensating offset: %v, %v", got, err)
	}
}

func TestAffineEvenSamplesAndBudget(t *testing.T) {
	a := affineModel(t, `package evens
type Event = Advance
type State = {u: Int, v: Int}
func initial() State { State(0, 1) }
func step(s State, e Event) State { State(s.u + 2, 2 * (s.u + 2) + 1) }
`)
	w := &v.Work{Limits: v.DefaultLimits()}
	got, err := affine(context.Background(), a, w)
	want := v.Law{Kind: v.Affine, Terms: terms([]int64{2, -1}), Level: -1}
	if err != nil || !reflect.DeepEqual(got, []v.Law{want}) {
		t.Fatalf("even displacements: %v, %v", got, err)
	}
	w.Limits.Candidates = w.Candidates + 1
	if got, err := affine(context.Background(), a, w); !errors.Is(err, v.ErrLimit) || len(got) != 0 {
		t.Fatalf("expected cumulative limit, got %v, %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := affine(ctx, a, w); !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation: %v", err)
	}
}

func TestAffineSkipsPhaseChoices(t *testing.T) {
	a := affineModel(t, `package phases
type Event = Toggle
type State = {on: Bool, x: Int, y: Int, z: Int, w: Int, k: Int}
func initial() State { State(false, 0, 0, 0, 0, 0) }
func step(s State, e Event) State {
  if s.on { initial() } else { State(true, 1, 2, 3, 4, 5) }
}
`)
	w := &v.Work{Limits: v.DefaultLimits()}
	got, err := affine(context.Background(), a, w)
	if err != nil || len(got) != 0 || w.Candidates != 0 {
		t.Fatalf("phase-only assignments: %v candidates=%d err=%v", got, w.Candidates, err)
	}
}
