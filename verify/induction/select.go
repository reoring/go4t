package induction

import "fmt"

// Select searches for a strengthening of the fixed target. Every visit to a
// state/event pair, including a replay or a rejected predecessor, consumes one
// unit of limit. Only the separate proof checker can certify the result.
func Select[S, E comparable](m Model[S, E], limit uint64) Selection {
	if len(m.IDs) > MaxCandidates || len(m.Predicates) > MaxCandidates {
		return Selection{Bound: errCandidateLimit.Error()}
	}
	if m.Width <= 0 || len(m.Events) == 0 || len(m.Events) != len(m.EventNames) || len(m.IDs) != len(m.Predicates) {
		return Selection{Problem: "incomplete induction model"}
	}
	s := selector[S, E]{
		model:   m,
		limit:   min(limit, MaxPairs),
		removed: make([]Removal, len(m.IDs)),
	}
	s.run()
	for i, id := range m.IDs {
		if d := s.removed[i]; d.Reason != "" {
			s.Dropped = append(s.Dropped, d)
		} else {
			s.Kept = append(s.Kept, id)
		}
	}
	return s.Selection
}

type selector[S, E comparable] struct {
	Selection
	model   Model[S, E]
	limit   uint64
	bits    []bool
	removed []Removal
}

func (s *selector[S, E]) run() {
	m := &s.model
	initial := m.Initial()
	safe := m.Safe(initial)
	if m.Initial() != initial || m.Safe(initial) != safe {
		s.Problem = "initial state or target did not reproduce"
		return
	}
	active := make([]int, 0, len(m.IDs))
	for i, predicate := range m.Predicates {
		if predicate(initial) {
			active = append(active, i)
			continue
		}
		// Confirm a base failure on the same initial value before removal.
		if predicate(initial) {
			s.Problem = "initial candidate failure did not reproduce"
			return
		}
		s.removed[i] = Removal{ID: m.IDs[i], Reason: "false initially"}
	}
	if !safe {
		s.Initial = m.Describe(initial)
		return
	}
	// The state count alone would overflow uint64 and exceed any pair
	// budget. Never shift by an unchecked width or allocate that many bits.
	if m.Width >= 64 {
		s.Bound = fmt.Sprintf("state domain exceeds pair limit %d (%d Boolean fields)", s.limit, m.Width)
		return
	}
	s.bits = make([]bool, m.Width)
	pending := make([]*StepWitness, len(m.IDs))
	for {
		s.Rounds++
		start := s.Pairs
		if !s.round(active, pending) {
			if s.Witness == nil && s.Problem == "" {
				s.Bound = fmt.Sprintf("pair limit %d reached in round %d", s.limit, s.Rounds)
			}
			return
		}
		// Commit refutations together. No predecessor in this round was
		// admitted using a weaker conjunction than the first predecessor.
		kept := active[:0]
		for _, i := range active {
			if w := pending[i]; w != nil {
				s.removed[i] = Removal{ID: m.IDs[i], Round: s.Rounds, Reason: "not preserved", Witness: w}
			} else {
				kept = append(kept, i)
			}
		}
		if len(kept) == len(active) {
			s.reduce(kept, s.Pairs-start)
			return
		}
		active = kept
	}
}

func (s *selector[S, E]) holds(state S, active []int) bool {
	if !s.model.Safe(state) {
		return false
	}
	for _, i := range active {
		if !s.model.Predicates[i](state) {
			return false
		}
	}
	return true
}

func (s *selector[S, E]) charge() bool {
	if s.Pairs == s.limit {
		return false
	}
	s.Pairs++
	return true
}

// scan streams the Boolean product in finite-domain order, then the complete
// declared alphabet. There is no multiplication by the size of the alphabet.
func (s *selector[S, E]) scan(active []int, visit func(S, int, S) bool) bool {
	m := &s.model
	for row := uint64(0); row < uint64(1)<<m.Width; row++ {
		if s.Pairs == s.limit {
			return false
		}
		for i := range s.bits {
			s.bits[i] = row&(1<<(m.Width-1-i)) != 0
		}
		before := m.MakeState(s.bits)
		eligible := s.holds(before, active)
		for j, event := range m.Events {
			if !s.charge() {
				return false
			}
			if eligible && !visit(before, j, m.Step(before, event)) {
				return false
			}
		}
	}
	return true
}

// Replay the very same input, including the frozen precondition. The caller
// also checks the failed postconditions before using the observation.
func (s *selector[S, E]) replay(active []int, before S, event int, after S) bool {
	if !s.charge() {
		return false
	}
	m := &s.model
	if m.MakeState(s.bits) != before || !s.holds(before, active) || m.Step(before, m.Events[event]) != after {
		s.Problem = "transition did not reproduce"
		return false
	}
	return true
}

func (s *selector[S, E]) round(active []int, pending []*StepWitness) bool {
	m := &s.model
	var failed []int
	return s.scan(active, func(before S, event int, after S) bool {
		safe := m.Safe(after)
		failed = failed[:0]
		if safe {
			for _, i := range active {
				if pending[i] == nil && !m.Predicates[i](after) {
					failed = append(failed, i)
				}
			}
			if len(failed) == 0 {
				return true
			}
		}
		if !s.replay(active, before, event, after) {
			return false
		}
		if m.Safe(after) != safe {
			s.Problem = "target result did not reproduce"
			return false
		}
		w := StepWitness{Before: m.Describe(before), Event: m.EventNames[event], After: m.Describe(after)}
		if !safe {
			w.Failed = m.Target
			s.Witness = &w
			return false
		}
		for _, i := range failed {
			if m.Predicates[i](after) {
				s.Problem = "candidate failure did not reproduce"
				return false
			}
			failure := w
			failure.Failed = m.IDs[i]
			pending[i] = &failure
		}
		return true
	})
}

// reduce builds a smaller conjunction from P. A counterexample to the trial
// must be excluded by some survivor, since the entire fixed point passed. Use
// the first such blocker, and rescan from the beginning. A trial is optional:
// only replace the fixed point after one complete, successful scan.
func (s *selector[S, E]) reduce(survivors []int, scanCost uint64) {
	var trial []int
	var included [MaxCandidates]bool
	for len(trial) < len(survivors) && scanCost <= s.limit-s.Pairs {
		blocker := -1
		ok := s.scan(trial, func(before S, event int, after S) bool {
			if s.holds(after, trial) {
				return true
			}
			if !s.replay(trial, before, event, after) {
				return false
			}
			if s.holds(after, trial) {
				s.Problem = "trial failure did not reproduce"
				return false
			}
			for _, i := range survivors {
				if !included[i] && !s.model.Predicates[i](before) {
					blocker = i
					return false
				}
			}
			s.Problem = "trial failure contradicts the checked candidate set"
			return false
		})
		if ok {
			for _, i := range survivors {
				if !included[i] {
					s.removed[i] = Removal{ID: s.model.IDs[i], Round: s.Rounds, Reason: "redundant"}
				}
			}
			return
		}
		if blocker < 0 {
			return
		}
		included[blocker] = true
		trial = append(trial, blocker)
	}
}
