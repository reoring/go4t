package replay_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/replay"
	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/linear"
	"github.com/reoring/go4t/verify/simulation"
)

type ledgerOp struct {
	name, key string
	amount    int64
}

// A real single-key Go ledger. Retries have distinct recorder IDs but carry
// the same payment. The receipt, not the client's memory, prevents a second
// debit. The fault adapter can only serve stale data the ledger committed.
type ledger struct {
	reserved          string
	balance, previous int64
	receipt           ledgerOp
	forgetReceipt     bool
}

var errNoSnapshot = errors.New("ledger: no earlier committed balance")

func (l *ledger) handle(_ int64, op ledgerOp, stale bool) (int64, error) {
	switch op.name {
	case "Reserve":
		if l.reserved != "" && l.reserved != op.key {
			return -2, nil
		}
		l.reserved = op.key
	case "Commit":
		if l.reserved == "" || l.reserved != op.key {
			return -1, nil
		}
		if l.receipt.key != "" {
			if l.receipt != op {
				return -2, nil // conflicting reuse of the payment key
			}
			if !l.forgetReceipt {
				return 0, nil
			}
		}
		l.receipt, l.previous = op, l.balance
		l.balance -= op.amount
	case "Balance":
		if stale {
			if l.receipt.key == "" {
				return 0, errNoSnapshot
			}
			return l.previous, nil
		}
		return l.balance, nil
	default:
		return 0, fmt.Errorf("unknown ledger operation %q", op.name)
	}
	return 0, nil
}

type ledgerClient struct {
	recorder          replay.Recorder[ledgerOp, int64]
	id                uint64
	waiting           map[uint64]bool
	canceled, expired int
}

func (c *ledgerClient) Invoke(op ledgerOp) uint64 {
	id := c.recorder.Invoke(c.id, op)
	c.waiting[id] = true
	return id
}

func (c *ledgerClient) Return(id uint64, reply int64) error {
	if !c.waiting[id] {
		return fmt.Errorf("late reply reached client: %d", id)
	}
	delete(c.waiting, id)
	return c.recorder.Return(id, reply)
}

func (c *ledgerClient) Stop(id uint64, cause error) error {
	if !c.waiting[id] {
		return fmt.Errorf("stopped inactive wait: %d", id)
	}
	delete(c.waiting, id)
	switch cause {
	case context.Canceled:
		c.canceled++
	case context.DeadlineExceeded:
		c.expired++
	default:
		return fmt.Errorf("unexpected stop: %v", cause)
	}
	return nil
}

func (c *ledgerClient) Crash() error {
	c.waiting = nil
	return nil
}

func (c *ledgerClient) Restart() error {
	c.id++
	c.waiting = make(map[uint64]bool)
	return nil
}

type ledgerStep struct {
	op    ledgerOp
	route simulation.Route
}

type ledgerObservation struct {
	calls                      []linear.Call[ledgerOp, int64]
	state                      ledger
	waiting, canceled, expired int
}

func sameLedger(a, b ledgerObservation) bool { return reflect.DeepEqual(a, b) }

func ledgerTrial(path []ledgerStep, broken bool) func(*decision.Tape) ([]simulation.Tick, ledgerObservation, error) {
	return func(tape *decision.Tape) ([]simulation.Tick, ledgerObservation, error) {
		l := ledger{balance: 100, forgetReceipt: broken}
		c := &ledgerClient{id: 1, waiting: make(map[uint64]bool)}
		link := simulation.Network[ledgerOp, int64]{Client: c, Handle: l.handle}
		queue := make([]simulation.Action, len(path))
		for i, step := range path {
			id, at := fmt.Sprintf("%s-%d", step.op.name, i), int64(4*i)
			if step.op.name == "Crash" {
				queue[i] = link.Crash(id, at, 2)
			} else {
				queue[i] = link.Send(id, at, step.op, step.route)
			}
		}
		p := simulation.Policy{TimeMode: simulation.Idle, MaxTime: 64, MaxSteps: 64, MaxPending: 24, MaxFaults: 16}
		ticks, err := simulation.Run(context.Background(), queue, tape, p)
		return ticks, ledgerObservation{c.recorder.History(), l, len(c.waiting), c.canceled, c.expired}, err
	}
}

func (o ledgerObservation) replies(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	for i, call := range o.calls {
		if (call.Output == nil) != (call.Return == nil) {
			t.Fatalf("partial response: %+v", call)
		}
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(call.Input.name + "=")
		if call.Output == nil {
			b.WriteByte('?')
		} else {
			fmt.Fprint(&b, *call.Output)
		}
	}
	return b.String()
}

func TestSimulationReservationReplay(t *testing.T) {
	path := []ledgerStep{
		{op: ledgerOp{"Reserve", "seat", 0}},
		{op: ledgerOp{"Commit", "seat", 10}, route: simulation.Route{DropReply: true}},
		{op: ledgerOp{name: "Crash"}},
		{op: ledgerOp{"Commit", "seat", 10}},
		{op: ledgerOp{name: "Balance"}},
	}
	trial := ledgerTrial(path, false)
	tape := decision.Generate(42, nil)
	ticks, good, err := trial(tape)
	if err != nil || tape.Finish() != nil || good.replies(t) != "Reserve=0 Commit=? Commit=0 Balance=90" || good.waiting != 0 {
		t.Fatalf("recovery: %s, waiting=%d, err=%v", good.replies(t), good.waiting, err)
	}
	if good.calls[1].Client == good.calls[2].Client || good.calls[1].ID == good.calls[2].ID || good.calls[1].Input != good.calls[2].Input {
		t.Fatalf("not a new invocation of the same payment after restart: %+v", good.calls)
	}
	w := decision.Witness{Subject: "ledger", Protocol: "lost-reply-restart/idle", Choices: tape.Entries()}
	if err := simulation.CheckReplay(w, "ledger", w.Protocol, ticks, good, trial, sameLedger); err != nil {
		t.Fatal(err)
	}
	// Same choices, different build: independently remeasure the balance.
	variant, err := w.Retest("ledger:no-guard", w.Protocol)
	if err != nil {
		t.Fatal(err)
	}
	again, bad, err := ledgerTrial(path, true)(variant)
	if err != nil || variant.Finish() != nil || !slices.Equal(again, ticks) || bad.replies(t) != "Reserve=0 Commit=? Commit=0 Balance=80" || !reflect.DeepEqual(good.calls[:3], bad.calls[:3]) {
		t.Fatalf("lost receipt: %s, ticks=%v err=%v", bad.replies(t), again, err)
	}
}

func TestSimulationDelivery(t *testing.T) {
	reserve := ledgerStep{op: ledgerOp{"Reserve", "book", 0}}
	commit := func(r simulation.Route) ledgerStep { return ledgerStep{ledgerOp{"Commit", "book", 7}, r} }
	pay := commit(simulation.Route{})
	balance := ledgerStep{op: ledgerOp{name: "Balance"}}
	stale := ledgerStep{balance.op, simulation.Route{Stale: true}}
	duplicate := commit(simulation.Route{Duplicate: true})
	crash := ledgerStep{op: ledgerOp{name: "Crash"}}
	for _, tc := range []struct {
		name                       string
		path                       []ledgerStep
		broken                     bool
		want                       string
		end                        int64
		waiting, canceled, expired int
		ticks                      []simulation.Tick
	}{
		{name: "lost-request", path: []ledgerStep{reserve, commit(simulation.Route{DropRequest: true}), balance, pay, balance},
			want: "Reserve=0 Commit=? Balance=100 Commit=0 Balance=93", end: 93, waiting: 1},
		{name: "lost-reply", path: []ledgerStep{reserve, commit(simulation.Route{DropReply: true}), balance, pay, balance},
			want: "Reserve=0 Commit=? Balance=93 Commit=0 Balance=93", end: 93, waiting: 1},
		{name: "overtake", path: []ledgerStep{reserve, commit(simulation.Route{RequestDelay: 6}), balance, balance},
			want: "Reserve=0 Commit=0 Balance=100 Balance=93", end: 93},
		{name: "duplicate", path: []ledgerStep{reserve, duplicate, balance},
			want: "Reserve=0 Commit=0 Balance=93", end: 93},
		{name: "duplicate-mutant", path: []ledgerStep{reserve, duplicate, stale, balance}, broken: true,
			want: "Reserve=0 Commit=0 Balance=93 Balance=86", end: 86},
		{name: "previous-commit", path: []ledgerStep{reserve, pay, stale, balance},
			want: "Reserve=0 Commit=0 Balance=100 Balance=93", end: 93},
		{name: "conflict", path: []ledgerStep{reserve, pay, {op: ledgerOp{"Commit", "book", 8}}, pay, balance},
			want: "Reserve=0 Commit=0 Commit=-2 Commit=0 Balance=93", end: 93},
		{name: "cancel-in-flight", path: []ledgerStep{reserve, commit(simulation.Route{RequestDelay: 2, CancelAfter: 1, DeadlineAfter: 3}), balance},
			want: "Reserve=0 Commit=? Balance=93", end: 93, canceled: 1},
		{name: "deadline-after-debit", path: []ledgerStep{reserve, commit(simulation.Route{ReplyDelay: 3, DeadlineAfter: 1}), balance},
			want: "Reserve=0 Commit=? Balance=93", end: 93, expired: 1},
		{name: "timely", path: []ledgerStep{reserve, commit(simulation.Route{ReplyDelay: 1, DeadlineAfter: 2, CancelAfter: 3}), balance},
			want: "Reserve=0 Commit=0 Balance=93", end: 93},
		{name: "queued-across-crash", path: []ledgerStep{reserve, commit(simulation.Route{RequestDelay: 5, ReplyDelay: 4, DeadlineAfter: 11}), crash, commit(simulation.Route{ReplyDelay: 2}), balance},
			want: "Reserve=0 Commit=? Commit=0 Balance=93", end: 93,
			ticks: []simulation.Tick{{At: 8, ID: "crash/Crash-2"}, {At: 9, ID: "request/Commit-1"}, {At: 10, ID: "restart/Crash-2"}, {At: 13, ID: "reply/Commit-1"}, {At: 14, ID: "reply/Commit-3"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trial := ledgerTrial(tc.path, tc.broken)
			tape := decision.Generate(7, nil)
			ticks, got, err := trial(tape)
			if err != nil || tape.Finish() != nil || got.replies(t) != tc.want || got.state.balance != tc.end || got.waiting != tc.waiting || got.canceled != tc.canceled || got.expired != tc.expired {
				t.Fatalf("%s state=%+v waiting=%d canceled=%d expired=%d err=%v", got.replies(t), got.state, got.waiting, got.canceled, got.expired, err)
			}
			for _, tick := range tc.ticks {
				if !slices.Contains(ticks, tick) {
					t.Fatalf("missing %v in %v", tick, ticks)
				}
			}
			w := decision.Witness{Subject: fmt.Sprintf("ledger:broken=%t", tc.broken), Protocol: tc.name + "/idle", Choices: tape.Entries()}
			if err := simulation.CheckReplay(w, w.Subject, w.Protocol, ticks, got, trial, sameLedger); err != nil {
				t.Fatal(err)
			}
		})
	}
	t.Run("no-snapshot", func(t *testing.T) {
		tape := decision.Generate(7, nil)
		_, got, err := ledgerTrial([]ledgerStep{stale}, false)(tape)
		if !errors.Is(err, errNoSnapshot) || tape.Finish() != nil || got.replies(t) != "Balance=?" || got.waiting != 1 {
			t.Fatalf("fabricated stale balance: %s err=%v", got.replies(t), err)
		}
	})
}

func TestSimulationDeadlineTie(t *testing.T) {
	trial := ledgerTrial([]ledgerStep{{op: ledgerOp{name: "Balance"}, route: simulation.Route{ReplyDelay: 1, DeadlineAfter: 1}}}, false)
	for _, tc := range []struct {
		first, want string
		expired     int
	}{
		{"deadline/", "Balance=?", 1},
		{"reply/", "Balance=100", 0},
	} {
		tape := decision.Generate(0, func(_ string, options []string) int {
			for i, id := range options {
				if strings.HasPrefix(id, tc.first) {
					return i
				}
			}
			return 0
		})
		ticks, got, err := trial(tape)
		if err != nil || tape.Finish() != nil || got.replies(t) != tc.want || got.expired != tc.expired || got.waiting != 0 {
			t.Fatalf("%s first: %s expired=%d ticks=%v err=%v", tc.first, got.replies(t), got.expired, ticks, err)
		}
	}
}
