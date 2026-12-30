package porcupine_test

import (
	"context"
	"testing"
	"time"

	"github.com/anishathalye/porcupine"
	"github.com/reoring/go4t/verify/linear"
)

func TestPorcupine(t *testing.T) {
	const budget = 100
	const timeout = time.Second
	model := linear.Model[int64, string, int64]{
		Initial: -1,
		Apply: func(s int64, op string) (int64, int64) {
			switch op {
			case "read":
				return s, s
			case "inc":
				return s + 1, 0
			case "write1":
				return 1, 0
			case "write2":
				return 2, 0
			default:
				panic("unknown register operation: " + op)
			}
		},
		EqualReply: func(a, b int64) bool { return a == b },
	}
	// Check observed replies directly, independently of the go4t model.
	reference := porcupine.Model{
		Init: func() any { return int64(-1) },
		Step: func(state, input, output any) (bool, any) {
			s, reply := state.(int64), output.(int64)
			switch op := input.(string); op {
			case "inc":
				return reply == 0, s + 1
			case "write1":
				return reply == 0, int64(1)
			case "write2":
				return reply == 0, int64(2)
			case "read":
				return reply == s, s
			default:
				panic("unknown Porcupine operation: " + op)
			}
		},
	}

	var positive, negative int
	var ops [3]porcupine.Operation
	compare := func(history []linear.Call[string, int64]) {
		for i, c := range history {
			ops[i] = porcupine.Operation{
				ClientId: int(c.Client), Input: c.Input, Output: *c.Output,
				Call: int64(c.Invoke), Return: int64(*c.Return),
			}
		}
		var want linear.Outcome
		switch verdict := porcupine.CheckOperationsTimeout(reference, ops[:], timeout); verdict {
		case porcupine.Ok:
			want = linear.Linearizable
			positive++
		case porcupine.Illegal:
			want = linear.NonLinearizable
			negative++
		default:
			t.Fatalf("Porcupine returned %s for %+v", verdict, ops)
		}
		got := linear.Check(context.Background(), model, history, linear.Limits{Configs: budget})
		if got.Outcome != want {
			t.Fatalf("history %+v: checker %+v, Porcupine wants %s", ops, got, want)
		}
	}
	for _, inputs := range [][3]string{
		{"inc", "inc", "read"},
		{"write2", "inc", "read"},
		{"write2", "write1", "read"},
		{"write2", "read", "read"},
	} {
		completedHistories(inputs, compare)
	}

	// 6!/2^3 schedules per labeled triple, two acknowledgments and five read values.
	const expected = 90 * (3*2*2*5 + 2*5*5)
	total := positive + negative
	t.Logf("Porcupine: completed histories=%d positive=%d negative=%d calls=3 budget=%d timeout=%s", total, positive, negative, budget, timeout)
	if total != expected || positive == 0 || negative == 0 {
		t.Fatalf("expected %d histories with both verdicts", expected)
	}
}

// Branch on each possible next invocation or response. Only completed
// schedules reach visit, which borrows the history until it returns.
func completedHistories(inputs [3]string, visit func([]linear.Call[string, int64])) {
	var history [3]linear.Call[string, int64]
	var returns [3]uint64
	var outputs [3]int64
	for i, op := range inputs {
		history[i] = linear.Call[string, int64]{
			ID: uint64(i + 1), Client: uint64(i), Input: op, Return: &returns[i], Output: &outputs[i],
		}
	}
	var extend func(uint64)
	extend = func(next uint64) {
		if next > uint64(2*len(history)) {
			visit(history[:])
			return
		}
		for i := range history {
			c := &history[i]
			switch {
			case c.Invoke == 0:
				c.Invoke = next
				extend(next + 1)
				c.Invoke = 0
			case returns[i] == 0:
				returns[i] = next
				replies := []int64{0, 1}
				if c.Input == "read" {
					replies = []int64{-1, 0, 1, 2, 3}
				}
				for _, reply := range replies {
					outputs[i] = reply
					extend(next + 1)
				}
				returns[i] = 0
			}
		}
	}
	extend(1)
}
