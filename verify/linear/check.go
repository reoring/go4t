package linear

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
)

// Bound recursion depth and the size of a single memo key independently of
// the configuration budget. Event ordinals and IDs still use all 64 bits.
const maxCalls = 4096

// Check looks for a sequential explanation of h, trying eligible calls in
// invocation order. Each distinct configuration costs one, including the root
// and a successful leaf. A nonpositive budget or more than 4096 calls yields
// Bounded. Cancellation is cooperative between pure model callbacks.
func Check[S comparable, Op, Reply any](ctx context.Context, m Model[S, Op, Reply], h []Call[Op, Reply], limits Limits) Result {
	_, r := checkFull(ctx, m, h, limits)
	return r
}

// Comparable alone allows mutable references, non-reflexive NaNs and
// dynamically unhashable interfaces. Match explore's immutable state domain.
func valueType(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Bool, reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	case reflect.Array:
		return valueType(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if !valueType(t.Field(i).Type) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// Validate the entire observation, including suffixes after any bad reply.
func validate[S comparable, Op, Reply any](m Model[S, Op, Reply], h []Call[Op, Reply]) (map[uint64]*Call[Op, Reply], Result) {
	if m.Apply == nil || m.EqualReply == nil {
		return nil, Result{Outcome: Invalid, Reason: "Apply and EqualReply are required"}
	}
	if t := reflect.TypeFor[S](); !valueType(t) {
		return nil, Result{Outcome: Unsupported, Reason: fmt.Sprintf("unsupported state type %s", t)}
	}
	if len(h) > maxCalls {
		return nil, Result{Outcome: Bounded, Reason: fmt.Sprintf("history exceeds %d calls", maxCalls)}
	}
	byID := make(map[uint64]*Call[Op, Reply], len(h))
	events := make(map[uint64]bool, 2*len(h))
	for i := range h {
		c := &h[i]
		if c.ID == 0 || byID[c.ID] != nil {
			return nil, Result{Outcome: Invalid, Reason: "call IDs must be distinct and positive"}
		}
		byID[c.ID] = c
		if (c.Return == nil) != (c.Output == nil) {
			return nil, Result{Outcome: Invalid, Reason: "return and output must both be present or both be absent"}
		}
		if c.Invoke == 0 || events[c.Invoke] || c.Return != nil && events[*c.Return] {
			return nil, Result{Outcome: Invalid, Reason: "event ordinals must be distinct and positive"}
		}
		events[c.Invoke] = true
		if c.Return != nil {
			if *c.Return <= c.Invoke {
				return nil, Result{Outcome: Invalid, Reason: "return must follow invocation"}
			}
			events[*c.Return] = true
		}
	}
	return byID, Result{}
}

type search[S comparable, Op, Reply any] struct {
	ctx   context.Context
	model Model[S, Op, Reply]
	calls []*Call[Op, Reply] // invocation order
	ends  []int              // indices into calls, in response order
	limit int
	work  int
}

func checkFull[S comparable, Op, Reply any](ctx context.Context, m Model[S, Op, Reply], h []Call[Op, Reply], limits Limits) (*search[S, Op, Reply], Result) {
	if ctx == nil {
		return nil, Result{Outcome: Invalid, Reason: "nil context"}
	}
	if err := ctx.Err(); err != nil {
		return nil, Result{Outcome: Unknown, Reason: err.Error()}
	}
	if _, r := validate(m, h); r.Outcome != "" {
		return nil, r
	}
	s := &search[S, Op, Reply]{ctx: ctx, model: m, limit: limits.Configs, calls: make([]*Call[Op, Reply], len(h))}
	for i := range h {
		s.calls[i] = &h[i]
	}
	slices.SortFunc(s.calls, func(a, b *Call[Op, Reply]) int { return cmp.Compare(a.Invoke, b.Invoke) })
	for i, c := range s.calls {
		if c.Return != nil {
			s.ends = append(s.ends, i)
		}
	}
	slices.SortFunc(s.ends, func(i, j int) int { return cmp.Compare(*s.calls[i].Return, *s.calls[j].Return) })
	return s, s.run(len(s.ends))
}

type mask []byte

func (m mask) has(i int) bool { return m[i/8]&(1<<(i%8)) != 0 }
func (m mask) flip(i int)     { m[i/8] ^= 1 << (i % 8) }

// run observes only the first n responses. An unselected completed call with
// the earliest return blocks precisely the invocations after that return.
// Thus candidates are always inside the cut; crossing calls remain eligible
// but have no observed reply yet. No predecessor matrix or prefix copy needed.
func (s *search[S, Op, Reply]) run(n int) Result {
	var cut uint64
	if n > 0 {
		cut = *s.calls[s.ends[n-1]].Return
	}
	type configuration struct {
		state S
		first int
		bits  string
	}
	dead := make(map[configuration]bool)
	used := make(mask, (len(s.calls)+7)/8)
	var order []uint64
	var visit func(S, int, int, int, int) Outcome
	visit = func(state S, first, end, done, depth int) Outcome {
		if s.ctx.Err() != nil {
			return Unknown
		}
		// All calls below first are selected and all at or above end are
		// unselected. Retain the exact intervening bits, not a fingerprint.
		for first < end && used.has(first) {
			first++
		}
		bits := used[first/8 : (end+7)/8]
		if dead[configuration{state, first, string(bits)}] {
			return NonLinearizable
		}
		if s.work >= s.limit {
			return Bounded
		}
		s.work++
		for done < n && used.has(s.ends[done]) {
			done++
		}
		if done == n {
			// Omit remaining pending calls. Prefix probes need no witness.
			if n == len(s.ends) {
				order = make([]uint64, depth)
			}
			return Linearizable
		}
		bound := *s.calls[s.ends[done]].Return
		for i := first; i < len(s.calls) && s.calls[i].Invoke < bound; i++ {
			if used.has(i) {
				continue
			}
			c := s.calls[i]
			next, reply := s.model.Apply(state, c.Input)
			if s.ctx.Err() != nil {
				return Unknown
			}
			if c.Return != nil && *c.Return <= cut {
				match := s.model.EqualReply(reply, *c.Output)
				if s.ctx.Err() != nil {
					return Unknown
				}
				if !match {
					continue
				}
			}
			used.flip(i)
			outcome := visit(next, first, max(end, i+1), done, depth+1)
			used.flip(i)
			if order != nil {
				order[depth] = c.ID
			}
			if outcome != NonLinearizable {
				return outcome
			}
		}
		// Backtracking has restored the selection; freeze it for the memo.
		dead[configuration{state, first, string(bits)}] = true
		return NonLinearizable
	}
	outcome := visit(s.model.Initial, 0, 0, 0, 0)
	if err := s.ctx.Err(); err != nil {
		return Result{Outcome: Unknown, Work: s.work, Reason: err.Error()}
	}
	r := Result{Outcome: outcome, Order: order, Work: s.work}
	if outcome == Bounded {
		r.Reason = "configuration budget exhausted"
	}
	return r
}

// Replay checks one proposed order without invoking the search. Each call is
// placed as early as possible after its invocation and all previous calls.
// As in Check, histories are limited to 4096 calls.
func Replay[S comparable, Op, Reply any](m Model[S, Op, Reply], h []Call[Op, Reply], order []uint64) error {
	return replay(context.Background(), m, h, order)
}

func replay[S comparable, Op, Reply any](ctx context.Context, m Model[S, Op, Reply], h []Call[Op, Reply], order []uint64) error {
	remaining, r := validate(m, h)
	if r.Outcome != "" {
		return errors.New(r.Reason)
	}
	if len(order) > len(h) {
		return errors.New("order longer than history")
	}
	resolved := make([]*Call[Op, Reply], len(order))
	var latest uint64
	for i, id := range order {
		c := remaining[id]
		if c == nil {
			return fmt.Errorf("unknown or repeated call ID %d", id)
		}
		delete(remaining, id)
		latest = max(latest, c.Invoke)
		if c.Return != nil && latest >= *c.Return {
			return fmt.Errorf("order violates real time at call %d", id)
		}
		resolved[i] = c
	}
	for i := range h {
		if h[i].Return != nil && remaining[h[i].ID] != nil {
			return fmt.Errorf("missing completed call %d", h[i].ID)
		}
	}
	state := m.Initial
	for _, c := range resolved {
		if err := ctx.Err(); err != nil {
			return err
		}
		next, reply := m.Apply(state, c.Input)
		if err := ctx.Err(); err != nil {
			return err
		}
		if c.Return != nil && !m.EqualReply(reply, *c.Output) {
			return fmt.Errorf("reply mismatch at call %d", c.ID)
		}
		state = next
	}
	return ctx.Err()
}
