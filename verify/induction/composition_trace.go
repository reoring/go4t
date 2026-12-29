package induction

import (
	"slices"

	"github.com/reoring/go4t/explore"
	"github.com/reoring/go4t/verify"
)

// TraceComposition searches the original model without invoking candidate
// predicates. The driver bounds the entire search and replay with one timeout.
// Only a reproduced violation returns a failed source name and, for a nonempty
// path, its final transition.
func TraceComposition[S, E comparable](m Model[S, E], effectName string, effect func(S, E) bool, states int) (verify.Report, string, *StepWitness) {
	if states <= 0 || m.Target == "" || len(m.Events) == 0 || len(m.Events) != len(m.EventNames) || (effect == nil) != (effectName == "") {
		return verify.Report{Verdict: verify.Unknown, Reason: "incomplete composition search model"}, "", nil
	}
	mismatch := verify.Report{Verdict: verify.Unknown, Reason: "composition violation did not reproduce at the same prefix"}
	initial := m.Initial()
	if !m.Safe(initial) {
		if m.Initial() != initial || m.Safe(initial) {
			return mismatch, "", nil
		}
		return verify.Report{Verdict: verify.Counterexample, Checked: 1, Events: []string{}}, m.Target, nil
	}
	failure := func(before S, e E, after S) string {
		if !m.Safe(after) {
			return m.Target
		}
		if effect != nil && !effect(before, e) {
			return effectName
		}
		return ""
	}

	// As in explore.Search, the FIFO doubles as a predecessor table. Unlike
	// a state predicate, an effect can fail on a return to an already checked
	// state. Test every edge, but charge only distinct original states.
	type node struct {
		state         S
		parent, event int
	}
	queue := []node{{state: initial}}
	seen := map[S]struct{}{initial: {}}
	for head, depth := 0, 0; head < len(queue); depth++ {
		for end := len(queue); head < end; head++ {
			before := queue[head].state
			for index, event := range m.Events {
				after := m.Step(before, event)
				_, known := seen[after]
				if !known && len(queue) == states {
					return verify.Report{Verdict: verify.Bounded, Checked: uint64(len(queue)), Reason: "state limit"}, "", nil
				}
				failed := failure(before, event, after)
				if failed == "" {
					if !known {
						seen[after] = struct{}{}
						queue = append(queue, node{state: after, parent: head, event: index})
					}
					continue
				}
				path := make([]string, depth+1)
				path[depth] = m.EventNames[index]
				for at, i := head, depth; i > 0; i-- {
					path[i-1] = m.EventNames[queue[at].event]
					at = queue[at].parent
				}
				if !replayComposition(m, failure, path, initial, before, after, failed) {
					return mismatch, "", nil
				}
				checked := uint64(len(queue))
				if !known {
					checked++
				}
				w := &StepWitness{Before: m.Describe(before), Event: path[depth], After: m.Describe(after), Failed: failed}
				return verify.Report{Verdict: verify.Counterexample, Checked: checked, Events: path}, failed, w
			}
		}
	}
	return verify.Report{Verdict: verify.Exhaustive, Checked: uint64(len(queue))}, "", nil
}

func replayComposition[S, E comparable](m Model[S, E], failure func(S, E, S) string, path []string, initial, before, after S, failed string) bool {
	start := m.Initial()
	if start != initial || !m.Safe(start) {
		return false
	}
	events := make([]namedEvent[E], len(m.Events))
	for i, value := range m.Events {
		events[i] = namedEvent[E]{name: m.EventNames[i], value: value}
	}
	// Mark a failing edge only for replay, so even a self-loop is checked
	// by explore.Replay. The prefix before this terminal point must be simple.
	type point struct {
		state  S
		failed bool
	}
	matched := false
	step := func(p point, e namedEvent[E]) point {
		next := m.Step(p.state, e.value)
		why := failure(p.state, e.value, next)
		if why != "" {
			matched = p.state == before && next == after && why == failed
		}
		return point{state: next, failed: why != ""}
	}
	r := explore.Replay(point{state: start}, events, step, func(p point) bool { return !p.failed }, path)
	return matched && r.Verdict == verify.Counterexample && slices.Equal(path, r.Events) && r.Checked == uint64(len(path))+1
}
