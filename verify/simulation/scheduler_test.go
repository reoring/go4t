package simulation

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify/decision"
)

func TestSchedulerVirtualDeadlines(t *testing.T) {
	const deadline int64 = 1 << 50
	const repeats = 100
	for _, tc := range []struct {
		reply int64
		last  bool
		want  string
	}{
		{deadline - 1, false, "completed"},
		{deadline, false, "expired"},
		{deadline, true, "completed"},
		{deadline + 1, true, "expired"},
	} {
		trial := func(tape *decision.Tape) ([]Tick, string, error) {
			state := "waiting"
			timer := func(id string, at int64, outcome string) Action {
				return Action{ID: id, At: at, Do: func(int64) ([]Action, error) {
					if state == "waiting" {
						state = outcome
					}
					return nil, nil
				}}
			}
			initial := []Action{timer("reply", tc.reply, "completed"), timer("deadline", deadline, "expired")}
			p := Policy{TimeMode: "idle", MaxSteps: 2, MaxPending: 2, MaxTime: deadline + 1}
			ticks, err := Run(context.Background(), initial, tape, p)
			return ticks, state, err
		}
		tape := decision.Generate(0, func(_ string, options []string) int {
			if tc.last {
				return len(options) - 1
			}
			return 0
		})
		ticks, state, err := trial(tape)
		want := []Tick{{tc.reply, "reply"}, {deadline, "deadline"}}
		if tc.want == "expired" {
			slices.Reverse(want)
		}
		if err != nil || state != tc.want || !slices.Equal(ticks, want) {
			t.Fatalf("reply=%d: got %s %v err=%v, want %s %v", tc.reply, state, ticks, err, tc.want, want)
		}
		if err := tape.Finish(); err != nil {
			t.Fatal(err)
		}
		entries := tape.Entries()
		matched := 0
		for range repeats {
			if err := CheckReplay(decision.Witness{Subject: "clock", Protocol: "deadline", Choices: entries}, "clock", "deadline", ticks, state, trial, func(a, b string) bool { return a == b }); err != nil {
				t.Fatalf("%d/%d strict matches for %v: %v", matched, repeats, ticks, err)
			}
			matched++
		}
		t.Logf("reply-deadline=%d result=%s ticks=%v decisions=%d strict matches=%d/%d", tc.reply-deadline, state, ticks, len(entries), matched, repeats)
	}
}

func TestSchedulerObservationVersusDrift(t *testing.T) {
	// An uncontrolled source changes even though the decision is identical.
	reads, id := 0, "read"
	trial := func(tape *decision.Tape) ([]Tick, int, error) {
		var observed int
		a := Action{ID: id, Do: func(int64) ([]Action, error) {
			reads++
			observed = reads
			return nil, nil
		}}
		ticks, err := Run(context.Background(), []Action{a}, tape, Policy{TimeMode: "idle", MaxSteps: 1, MaxPending: 1})
		return ticks, observed, err
	}
	tape := decision.Generate(0, nil)
	ticks, first, err := trial(tape)
	if err != nil || first != 1 {
		t.Fatalf("initial observation=%d err=%v", first, err)
	}
	entries := tape.Entries()
	err = CheckReplay(decision.Witness{Subject: "counter", Protocol: "read", Choices: entries}, "counter", "read", ticks, first, trial, func(a, b int) bool { return a == b })
	if !errors.Is(err, ErrNondeterministic) || reads != 2 {
		t.Fatalf("changed observation: reads=%d err=%v", reads, err)
	}
	id = "replacement"
	err = CheckReplay(decision.Witness{Subject: "counter", Protocol: "read", Choices: entries}, "counter", "read", ticks, first, trial, func(a, b int) bool { return a == b })
	if !errors.Is(err, decision.ErrDrift) || reads != 2 {
		t.Fatalf("stale ready set: reads=%d err=%v", reads, err)
	}
	t.Logf("independent reads=%d/3 attempts; changed observation after first=%d; stale choice=%v", reads, first, err)
}

func TestSchedulerClockModes(t *testing.T) {
	var observed []Tick
	var action func(string, int64) Action
	action = func(id string, at int64) Action {
		return Action{ID: id, At: at, Do: func(now int64) ([]Action, error) {
			observed = append(observed, Tick{now, id})
			if len(observed) > 5 {
				t.Fatal("executed beyond step budget")
			}
			if id == "work" {
				return []Action{action(id, now)}, nil
			}
			return nil, nil
		}}
	}
	initial := []Action{action("work", 0), action("alarm", 11), action("bell", 7)}
	w := Tick{0, "work"}
	for _, tc := range []struct {
		mode      string
		want      []Tick
		decisions int
	}{
		{"idle", []Tick{w, w, w, w, w}, 5},
		{"bounded", []Tick{w, w, {7, "bell"}, {7, "work"}, {11, "alarm"}}, 5},
		{"explicit", []Tick{{11, "alarm"}, {11, "bell"}, {11, "work"}, {11, "work"}, {11, "work"}}, 7},
	} {
		observed = nil
		tape := decision.Generate(0, func(site string, options []string) int {
			if site != "ready" {
				t.Fatalf("unexpected site %q", site)
			}
			if i := slices.Index(options, "@advance"); i >= 0 {
				if tc.mode != "explicit" || i != len(options)-1 {
					t.Fatalf("%s: invalid clock option %v", tc.mode, options)
				}
				return i
			}
			return 0
		})
		p := Policy{TimeMode: tc.mode, Quantum: 2, MaxSteps: 5, MaxPending: 3, MaxTime: 11}
		ticks, err := Run(context.Background(), initial, tape, p)
		decisions := len(tape.Entries())
		if !errors.Is(err, ErrLimit) || !slices.Equal(ticks, tc.want) || !slices.Equal(observed, ticks) || decisions != tc.decisions {
			t.Fatalf("%s: ticks=%v observed=%v decisions=%d err=%v", tc.mode, ticks, observed, decisions, err)
		}
		t.Logf("%s quantum=%d ready steps=%d/%d decisions=%d ticks=%v cutoff=%v", tc.mode, p.Quantum, len(observed), p.MaxSteps, decisions, ticks, err)
	}
}

func TestSchedulerQueueAndTapeOwnership(t *testing.T) {
	var times []int64
	initial := []Action{{ID: "wake", At: 9, Do: func(now int64) ([]Action, error) {
		times = append(times, now)
		return nil, nil
	}}}
	p := Policy{TimeMode: "explicit", MaxSteps: 1, MaxPending: 1, MaxTime: 9}
	// Each run needs its own advance from zero; only the caller can tell when
	// both runs have consumed their part of the same tape.
	pair := []decision.Choice{
		{Site: "ready", Kind: "choice", Options: []string{"@advance"}},
		{Site: "ready", Kind: "choice", Options: []string{"wake"}},
	}
	tape := decision.Strict(append(pair, pair...))
	for range 2 {
		ticks, err := Run(context.Background(), initial, tape, p)
		if err != nil || !slices.Equal(ticks, []Tick{{9, "wake"}}) {
			t.Fatalf("ticks=%v err=%v", ticks, err)
		}
	}
	if err := tape.Finish(); err != nil || !slices.Equal(times, []int64{9, 9}) {
		t.Fatalf("wake times=%v err=%v", times, err)
	}
}

func TestSchedulerRejections(t *testing.T) {
	var calls int
	makeAction := func(id string, at int64, fault bool, more ...Action) Action {
		return Action{ID: id, At: at, Fault: fault, Do: func(int64) ([]Action, error) {
			calls++
			return more, nil
		}}
	}
	a, b := makeAction("a", 0, false), makeAction("b", 1, false)
	p := Policy{TimeMode: "idle", MaxSteps: 4, MaxPending: 2, MaxTime: 2, MaxFaults: 1}
	for _, tc := range []struct {
		name    string
		initial []Action
		entered int
		limit   bool
	}{
		{"initial overflow", []Action{a, b, makeAction("c", 2, false)}, 0, true},
		{"pending plus new", []Action{makeAction("spawn", 0, false, a, makeAction("c", 2, false)), b}, 1, true},
		{"time", []Action{a, makeAction("late", 3, false)}, 1, true},
		{"faults", []Action{makeAction("drop", 0, true), makeAction("crash", 1, true)}, 1, true},
		{"duplicate", []Action{a, a}, 0, false},
		{"still pending", []Action{makeAction("spawn", 0, false, b), b}, 1, false},
		{"past", []Action{makeAction("spawn", 1, false, a)}, 1, false},
		{"reserved", []Action{makeAction("@advance", 0, false)}, 0, false},
		{"empty ID", []Action{makeAction("", 0, false)}, 0, false},
		{"missing callback", []Action{{ID: "broken"}}, 0, false},
	} {
		calls = 0
		ticks, err := Run(context.Background(), tc.initial, decision.Generate(0, nil), p)
		if err == nil || errors.Is(err, ErrLimit) != tc.limit || errors.Is(err, decision.ErrDrift) || calls != tc.entered || len(ticks) != calls {
			t.Fatalf("%s: entered=%d ticks=%v err=%v", tc.name, calls, ticks, err)
		}
		t.Logf("%s: entered=%d/%d steps, stopped by %v", tc.name, calls, p.MaxSteps, err)
	}
}

func TestSchedulerCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	initial := []Action{{ID: "cancel", Do: func(int64) ([]Action, error) {
		calls++
		cancel()
		return nil, nil
	}}}
	p := Policy{TimeMode: "idle", MaxSteps: 1, MaxPending: 1}
	for _, want := range []int{1, 0} { // during the final action, then before entry
		ticks, err := Run(ctx, initial, decision.Generate(0, nil), p)
		if !errors.Is(err, context.Canceled) || len(ticks) != want || calls != 1 {
			t.Fatalf("ticks=%v calls=%d err=%v", ticks, calls, err)
		}
	}
}

// Two workers each read and update a shared counter. The scheduler can
// interleave only the declared cuts. Enumerate the small choice tree by
// replaying each branch from a fresh state, not by cloning Go closures.
func TestScheduleSpace(t *testing.T) {
	var n int
	reset := func() ([]Action, error) {
		n = 0
		start := func(id string) Action {
			return Action{ID: id + "/read", Do: func(now int64) ([]Action, error) {
				observed := n
				return []Action{{ID: id + "/write", At: now, Do: func(int64) ([]Action, error) {
					n = observed + 1
					return nil, nil
				}}}, nil
			}}
		}
		return []Action{start("b"), start("a")}, nil
	}
	ctx := context.Background()
	policy := Policy{TimeMode: Idle, MaxPending: 2, MaxSteps: 4}
	trial := func(tape *decision.Tape) ([]Tick, int, error) {
		actions, _ := reset()
		ticks, err := Run(ctx, actions, tape, policy)
		return ticks, n, err
	}
	var lost, correct int
	visited := make(map[[4]string]bool)
	count, err := Enumerate(ctx, policy, 6, reset, func(ticks []Tick, choices []decision.Choice) error {
		if len(ticks) != 4 {
			t.Fatal(ticks)
		}
		key := [4]string{ticks[0].ID, ticks[1].ID, ticks[2].ID, ticks[3].ID}
		if visited[key] {
			t.Fatalf("duplicate order %q", key)
		}
		visited[key] = true
		observed := n
		if err := CheckReplay(decision.Witness{Subject: "workers", Protocol: "increments", Choices: choices}, "workers", "increments", ticks, observed, trial, func(a, b int) bool { return a == b }); err != nil {
			t.Fatal(err)
		}
		// The final value is 1 iff both reads happened before either write.
		if ticks[1].ID == "a/read" || ticks[1].ID == "b/read" {
			if observed != 1 {
				t.Fatal(ticks, observed)
			}
			lost++
		} else {
			if observed != 2 {
				t.Fatal(ticks, observed)
			}
			correct++
		}
		return nil
	})
	if err != nil || count != 6 {
		t.Fatal(count, err)
	}
	if lost != 4 || correct != 2 {
		t.Fatalf("lost=%d correct=%d", lost, correct)
	}
	t.Logf("two read/write actors: %d lost updates, %d serial results across all %d declared schedules; all replayed", lost, correct, lost+correct)
	ignore := func([]Tick, []decision.Choice) error { return nil }
	if count, err := Enumerate(ctx, policy, 5, reset, ignore); count != 5 || !errors.Is(err, ErrLimit) {
		t.Fatal(count, err)
	}
	resets := 0
	unstable := func() ([]Action, error) {
		initial, _ := reset()
		resets++
		if resets > 1 {
			initial[1].ID = "replacement"
		}
		return initial, nil
	}
	if count, err := Enumerate(ctx, policy, 6, unstable, ignore); count != 1 || !errors.Is(err, decision.ErrDrift) {
		t.Fatalf("changed ready set: %d %v", count, err)
	}
}
