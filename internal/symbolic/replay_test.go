package symbolic

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/reoring/go4t/codegen"
)

func replayFixture(t *testing.T, target, allowed string) *Model {
	t.Helper()
	// Both selected function names collide with Event mirror constants.
	const source = `package machine

type Event = Fire | Reset | Arm
type Phase = Spent | Armed | Idle deriving Eq
type State = Cell{phase: Phase, requestID: Int, last: Event, enabled: Bool}
func initial() State { Cell(Idle, 9223372036854775807, Reset, false) }
func eventFire(s State) Bool { s.phase != Spent }
func eventArm(s State, e Event) Bool { match e { Fire => s.enabled | _ => true } }
func ready(s State) Bool { s.enabled }
func step(s State, e Event) State {
  match e {
    Fire => s{phase: Spent, requestID: s.requestID + 1, last: e}
    Reset => initial()
    Arm => s{phase: Armed, last: e, enabled: true}
  }
}
`
	m, err := load(context.Background(), Request{Files: map[string][]byte{"machine.gt": []byte(source)}, Target: target, Allowed: allowed, Tool: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestReplayConcretePrefixes(t *testing.T) {
	ctx := context.Background()
	r, err := newReplayer(ctx, replayFixture(t, "eventFire", "eventArm"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	start := []int64{2, math.MaxInt64, 1, 0}
	armed := []int64{1, math.MaxInt64, 2, 1}
	spent := []int64{0, math.MinInt64, 0, 1}
	for _, tc := range []struct {
		word            []int
		states          [][]int64
		unsafe, refused int
	}{
		{nil, [][]int64{start}, -1, -1},
		{[]int{2}, [][]int64{start, armed}, -1, -1},
		{[]int{0, 2}, [][]int64{start}, -1, 0},
		{[]int{2, 1, 0, 2}, [][]int64{start, armed, start}, -1, 2},
		{[]int{2, 0, 1}, [][]int64{start, armed, spent}, 2, -1},
		{[]int{2, 0}, [][]int64{start, armed, spent}, 2, -1},
	} {
		got, err := r.Run(ctx, tc.word)
		if err != nil || got.Unsafe != tc.unsafe || got.Refused != tc.refused || !slices.EqualFunc(got.States, tc.states, slices.Equal[[]int64]) {
			t.Fatalf("replay %v: %+v, %v", tc.word, got, err)
		}
	}
	for _, word := range [][]int{{-1}, {3}, {0, -1}, {2, 0, 3}} {
		if _, err := r.Run(ctx, word); err == nil {
			t.Fatalf("accepted invalid event word %v", word)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.Run(canceled, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled replay: %v", err)
	}
}

func TestReplayUnsafeInitial(t *testing.T) {
	ctx := context.Background()
	r, err := newReplayer(ctx, replayFixture(t, "ready", ""))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	for _, word := range [][]int{{2}, {}} {
		got, err := r.Run(ctx, word)
		if err != nil || got.Unsafe != 0 || got.Refused != -1 || len(got.States) != 1 || got.States[0][3] != 0 {
			t.Fatalf("unsafe start: %+v, %v", got, err)
		}
	}
}

func TestReplayRejectsChangedBindings(t *testing.T) {
	m := replayFixture(t, "eventFire", "eventArm")
	pkg, err := codegen.GeneratePackage(m.Program, "candidate", "", codegen.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*Model){
		func(q *Model) { q.Events = []string{"Arm", "Reset", "Fire"} },
		func(q *Model) { q.Constructor = "Other" },
		func(q *Model) { q.Target = "EventFireFn" },
		func(q *Model) { q.Allowed = "EventArmFn" },
		func(q *Model) { q.Fields[1].Name = "requestId" },
		func(q *Model) { q.Enums["Phase"] = []string{"Idle", "Armed", "Spent"} },
	} {
		q := *m
		q.Fields = slices.Clone(m.Fields)
		q.Enums = map[string][]string{"Phase": m.Enums["Phase"], "Event": m.Enums["Event"]}
		mutate(&q)
		if _, _, err := replayDriver(&q, pkg.Exports); !errors.Is(err, errReplaySchema) {
			t.Fatalf("accepted changed replay binding: %v", err)
		}
	}
}
