package linear

import (
	"context"
	"math"
	"slices"
	"testing"
)

type call = Call[string, int]

func completed(id, start, end uint64, op string, reply int) call {
	return call{ID: id, Invoke: start, Return: &end, Input: op, Output: &reply}
}

func register() Model[int, string, int] {
	return Model[int, string, int]{
		Apply: func(state int, op string) (int, int) {
			switch op {
			case "inc":
				return state + 1, 0
			case "clear":
				return 0, 0
			case "get":
				return state, state
			}
			panic(op)
		},
		EqualReply: func(a, b int) bool { return a == b },
	}
}

// Enumerate all ordered subsets. Check mandatory calls and every pairwise
// precedence edge directly, independently of the search frontier and Replay.
func possible(h []call) bool {
	m := register()
	legal := func(order []int) bool {
		for i := range h {
			if h[i].Return != nil && !slices.Contains(order, i) {
				return false
			}
		}
		state := m.Initial
		for p, i := range order {
			for _, j := range order[p+1:] {
				if end := h[j].Return; end != nil && *end < h[i].Invoke {
					return false
				}
			}
			next, reply := m.Apply(state, h[i].Input)
			if h[i].Output != nil && reply != *h[i].Output {
				return false
			}
			state = next
		}
		return true
	}
	indices := make([]int, len(h))
	for i := range indices {
		indices[i] = i
	}
	var permute func(int) bool
	permute = func(n int) bool {
		if legal(indices[:n]) {
			return true
		}
		for i := n; i < len(indices); i++ {
			indices[i], indices[n] = indices[n], indices[i]
			if permute(n + 1) {
				return true
			}
			indices[i], indices[n] = indices[n], indices[i]
		}
		return false
	}
	return permute(0)
}

func checkRegister(t *testing.T, h []call, budget int, want Outcome) Result {
	t.Helper()
	r := Check(context.Background(), register(), h, Limits{Configs: budget})
	if r.Outcome != want || r.Work > max(0, budget) || r.Prefix != 0 || want != Linearizable && len(r.Order) != 0 {
		t.Fatalf("history %+v budget %d: got %+v, want %s", h, budget, r, want)
	}
	if want == Linearizable {
		if err := Replay(register(), h, r.Order); err != nil {
			t.Fatalf("unreplayable order %v: %v", r.Order, err)
		}
	}
	return r
}

func TestCheckPermutationOracle(t *testing.T) {
	variants := func(id, start uint64, ends ...uint64) []call {
		var out []call
		for _, op := range []string{"inc", "clear", "get"} {
			out = append(out, call{ID: id, Invoke: start, Input: op})
			for _, end := range ends {
				out = append(out, completed(id, start, end, op, 0))
				if op == "get" {
					out = append(out, completed(id, start, end, op, 1), completed(id, start, end, op, 2))
				}
			}
		}
		return out
	}
	first, second, third := variants(30, 1, 2, 5, 8), variants(10, 3, 4, 6, 9), variants(20, 7, 10)
	for _, a := range first {
		for _, b := range second {
			for _, c := range third {
				h := []call{b, c, a} // unordered, overlapping, same client
				want := NonLinearizable
				if possible(h) {
					want = Linearizable
				}
				checkRegister(t, h, 16, want) // at most 1 + 3 + 6 + 6 configurations
			}
		}
	}
	t.Logf("independent ordered-subset comparisons: %d", len(first)*len(second)*len(third))
}

func TestCheckPendingAndPrecedence(t *testing.T) {
	lost := call{ID: 1, Invoke: 1, Input: "inc"}
	checkRegister(t, nil, 1, Linearizable)
	checkRegister(t, []call{lost}, 1, Linearizable)
	h := []call{lost, completed(2, 2, 3, "get", 0), completed(3, 4, 5, "get", 1)}
	if r := checkRegister(t, h, 16, Linearizable); !slices.Equal(r.Order, []uint64{2, 1, 3}) {
		t.Fatalf("lost increment must take effect between reads: %+v", r)
	}
	checkRegister(t, []call{lost, completed(2, 2, 3, "get", 2)}, 3, NonLinearizable)
	lost.Invoke = 4
	checkRegister(t, []call{lost, completed(2, 2, 3, "get", 1)}, 3, NonLinearizable)
	// Both orders select the same IDs, but only clear then inc explains 1.
	checkRegister(t, []call{completed(1, 1, 4, "inc", 0), completed(2, 2, 3, "clear", 0), completed(3, 5, 6, "get", 1)}, 16, Linearizable)
}

func TestCheckExactMemoAndCutoff(t *testing.T) {
	var h []call
	for i := uint64(1); i <= 8; i++ {
		h = append(h, completed(i, i, i+8, "inc", 0))
	}
	h = append(h, completed(9, 17, 18, "get", 0))
	// Commuting increments: all 8! orders fail but exactly 2^8 sets suffice.
	if r := checkRegister(t, h, 256, NonLinearizable); r.Work != 256 {
		t.Fatalf("unexpected configuration count: %+v", r)
	}
	checkRegister(t, h, 255, Bounded)
	*h[8].Output = 8
	checkRegister(t, h, 10, Linearizable)
	for n := -1; n < 10; n++ {
		if r := checkRegister(t, h, n, Bounded); r.Work != max(0, n) {
			t.Fatalf("cutoff %d: %+v", n, r)
		}
	}
}

func TestCheckWideHistory(t *testing.T) {
	const n = 130
	h := make([]call, n)
	for i := range h {
		end := uint64(math.MaxUint64) - 4*uint64(i)
		h[i] = completed(math.MaxUint64-uint64(i), end-1, end, "inc", 0)
	}
	checkRegister(t, h, n+1, Linearizable)
	// The first invocation must stay unselected across multiple mask words.
	h = append(h, completed(1, 1, math.MaxUint64-2, "get", n-1))
	checkRegister(t, h, n+2, Linearizable)
	*h[n].Output = n + 1
	checkRegister(t, h, n+1, NonLinearizable)
}

func TestCheckHistoryBound(t *testing.T) {
	h := make([]call, maxCalls+1)
	for i := range h {
		h[i] = call{ID: uint64(i + 1), Invoke: uint64(i + 1), Input: "inc"}
	}
	if r := checkRegister(t, h, 1, Bounded); r.Work != 0 || Replay(register(), h, nil) == nil {
		t.Fatalf("oversized history: %+v", r)
	}
}

func TestReplayOrder(t *testing.T) {
	h := []call{completed(4, 1, 6, "get", 1), completed(3, 2, 3, "inc", 0), completed(2, 4, 5, "get", 1), {ID: 1, Invoke: 7, Input: "clear"}}
	for _, order := range [][]uint64{{3, 4, 2}, {3, 2, 4, 1}} {
		if err := Replay(register(), h, order); err != nil {
			t.Fatalf("legal order %v: %v", order, err)
		}
	}
	for _, order := range [][]uint64{{3, 4}, {3, 4, 4, 2}, {3, 4, 2, 8}, {4, 3, 2}, {3, 4, 2, 1, 1}} {
		if err := Replay(register(), h, order); err == nil {
			t.Fatalf("accepted missing, duplicate, unknown or mismatched order %v", order)
		}
	}
	reads := []call{completed(1, 1, 2, "get", 0), completed(2, 3, 4, "get", 0)}
	if err := Replay(register(), reads, []uint64{2, 1}); err == nil {
		t.Fatal("accepted reversed non-overlapping reads with identical replies")
	}
}

func TestCheckMalformed(t *testing.T) {
	c := completed(1, 2, 5, "get", 0)
	for _, bad := range []call{
		completed(0, 3, 4, "get", 0), completed(2, 0, 4, "get", 0), completed(2, 3, 3, "get", 0),
		completed(2, 4, 3, "get", 0), completed(2, 3, 0, "get", 0), completed(1, 3, 4, "get", 0),
		completed(2, 2, 4, "get", 0), completed(2, 3, 5, "get", 0), completed(2, 5, 6, "get", 0), completed(2, 1, 2, "get", 0),
		{ID: 2, Invoke: 3, Output: c.Output}, {ID: 2, Invoke: 3, Return: completed(2, 3, 4, "get", 0).Return},
	} {
		h := []call{c, bad}
		if r := checkRegister(t, h, 8, Invalid); r.Work != 0 || Replay(register(), h, []uint64{1, 2}) == nil {
			t.Fatalf("malformed history accepted: %+v", h)
		}
	}
	m := register()
	for _, bad := range []Model[int, string, int]{{Apply: m.Apply}, {EqualReply: m.EqualReply}} {
		if r := Check(context.Background(), bad, nil, Limits{1}); r.Outcome != Invalid || Replay(bad, nil, nil) == nil {
			t.Fatalf("missing callback: %+v", r)
		}
	}
	if r := Check(nil, m, nil, Limits{1}); r.Outcome != Invalid {
		t.Fatalf("nil context: %+v", r)
	}
}

func TestCheckStateAndReplyTypes(t *testing.T) {
	type state struct{ Count [1]int }
	m := Model[state, int, []int]{
		Apply: func(s state, x int) (state, []int) {
			s.Count[0] += x
			return s, s.Count[:]
		},
		EqualReply: slices.Equal[[]int],
	}
	end, reply := uint64(2), []int{3}
	h := []Call[int, []int]{{ID: 1, Invoke: 1, Return: &end, Input: 3, Output: &reply}}
	if r := Check(context.Background(), m, h, Limits{2}); r.Outcome != Linearizable || Replay(m, h, r.Order) != nil {
		t.Fatalf("value state with custom reply comparison: %+v", r)
	}
	type unsafeState struct{ Value any }
	bad := Model[unsafeState, string, int]{
		Initial:    unsafeState{Value: []int{1}},
		Apply:      func(s unsafeState, op string) (unsafeState, int) { return s, 0 },
		EqualReply: register().EqualReply,
	}
	if r := Check(context.Background(), bad, nil, Limits{1}); r.Outcome != Unsupported || Replay(bad, nil, nil) == nil {
		t.Fatalf("dynamically unhashable state: %+v", r)
	}
}

func TestCheckCancellation(t *testing.T) {
	for _, atReply := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		m := register()
		if atReply {
			m.EqualReply = func(a, b int) bool { cancel(); return a == b }
		} else {
			m.Apply = func(s int, op string) (int, int) { cancel(); return s, 0 }
		}
		for _, work := range []int{1, 0} {
			r := Check(ctx, m, []call{completed(1, 1, 2, "get", 1)}, Limits{2})
			if r.Outcome != Unknown || r.Work != work || len(r.Order) != 0 {
				t.Fatalf("canceled on last mismatch or before start: %+v", r)
			}
		}
		cancel()
	}
}
