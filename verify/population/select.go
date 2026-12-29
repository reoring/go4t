package population

import "fmt"

const (
	MaxCandidates = 256
	MaxPairs      = 1_000_000
)

// Select finds a strengthening for the fixed role obligations. A failure is
// about an arbitrary predecessor, not a path from the initial population.
// Pair may be nil when the model declares no ordered-pair requirement.
func Select(m Model, pool []Helper, limit uint64) Selection {
	if len(pool) > MaxCandidates {
		return Selection{Bound: fmt.Sprintf("candidate limit exceeded (maximum %d)", MaxCandidates)}
	}
	if m.SharedCount <= 0 || m.WorkerCount <= 0 || len(m.Events) == 0 || len(m.Extra) > len(pool) ||
		m.Global == nil || m.Local == nil || m.Effect == nil || m.Step == nil {
		return Selection{Problem: "incomplete population model"}
	}
	g, a := m.InitialShared, m.InitialWorker
	switch {
	case !m.Global(g):
		return Selection{Problem: "initial global predicate failed"}
	case !m.Local(g, a):
		return Selection{Problem: "initial local predicate failed"}
	case m.Pair != nil && !m.Pair(g, a, a):
		return Selection{Problem: "initial pair predicate failed"}
	}
	s := selector{model: m, pool: pool, limit: min(limit, MaxPairs)}
	active := make([]int, 0, len(pool))
	for i, h := range pool {
		if h.Arity < 0 || h.Arity > 2 || (h.Function != "") != (i < len(m.Extra)) || i < len(m.Extra) && m.Extra[i] == nil {
			return Selection{Problem: "incomplete population helper pool"}
		}
		if s.holds(i, g, a, a) {
			active = append(active, i)
		}
	}
	for {
		s.Rounds++
		var drop [MaxCandidates]bool
		failure, ok := s.scan(active, &drop)
		if !ok {
			s.Bound = fmt.Sprintf("role valuation limit %d reached in round %d", s.limit, s.Rounds)
			break
		}
		if failure.role != "" {
			s.Problem = failure.role + " role obligation failed"
			break
		}
		// Only weaken the predecessor after the entire round. Removing a
		// schema removes it for every position and both pair orientations.
		kept := active[:0]
		for _, i := range active {
			if !drop[i] {
				kept = append(kept, i)
			}
		}
		if len(kept) == len(active) {
			s.Kept = s.reduce(kept)
			break
		}
		active = kept
	}
	return s.Selection
}

type selector struct {
	Selection
	model Model
	pool  []Helper
	limit uint64
	group [3][]int // active pool indices by arity
}

func (s *selector) holds(i, g, a, b int) bool {
	if i < len(s.model.Extra) {
		return s.model.Extra[i](g, a, b)
	}
	fact := func(atom Atom) bool {
		v := [...]int{g, a, b}[atom.Argument]
		if atom.Enum {
			return v == atom.Index
		}
		return v&(1<<atom.Index) != 0
	}
	h := &s.pool[i]
	for _, p := range h.If {
		if !fact(p) {
			return true
		}
	}
	return fact(h.Then)
}

// check evaluates P0, P1 or P2. Only postconditions in elimination rounds
// collect refutations; all premises and reduction trials require every term.
func (s *selector) check(arity, g, a, b int, drop *[MaxCandidates]bool) bool {
	m := &s.model
	if arity == 0 && !m.Global(g) || arity == 1 && !m.Local(g, a) || arity == 2 && m.Pair != nil && !m.Pair(g, a, b) {
		return false
	}
	for _, i := range s.group[arity] {
		if drop != nil && drop[i] || s.holds(i, g, a, b) {
			continue
		}
		if drop == nil {
			return false
		}
		drop[i] = true
	}
	return true
}

func (s *selector) related(g, a, b int) bool {
	return s.check(2, g, a, b, nil) && s.check(2, g, b, a, nil)
}

func (s *selector) charge() bool {
	if s.Pairs == s.limit {
		return false
	}
	s.Pairs++
	return true
}

type roleFailure struct {
	role    string
	shared  int
	workers []int // positions, not distinct ordinals
}

// scan shares an edge among obligations with the same role valuation. Charge
// before filtering each tuple, even if the entire domain is disconnected.
// The boolean is false only when the scan exhausted its budget.
func (s *selector) scan(active []int, drop *[MaxCandidates]bool) (roleFailure, bool) {
	for k := range s.group {
		s.group[k] = s.group[k][:0]
	}
	for _, i := range active {
		k := s.pool[i].Arity
		s.group[k] = append(s.group[k], i)
	}
	m := &s.model
	pairs := m.Pair != nil || len(s.group[2]) > 0
	for g := range m.SharedCount {
		global := s.check(0, g, 0, 0, nil)
		for a := range m.WorkerCount {
			one := global && s.check(1, g, a, 0, nil)
			for e := range m.Events {
				if !s.charge() {
					return roleFailure{}, false
				}
				if !one {
					continue
				}
				next, actor := m.Step(g, a, e)
				if !s.check(0, next, 0, 0, drop) {
					return roleFailure{"shared", g, []int{a}}, true
				}
				if !s.check(1, next, actor, 0, drop) {
					return roleFailure{"own", g, []int{a}}, true
				}
				if !m.Effect(g, a, e) {
					return roleFailure{"effect", g, []int{a}}, true
				}
				for b := range m.WorkerCount {
					if !s.charge() {
						return roleFailure{}, false
					}
					if !s.check(1, g, b, 0, nil) || pairs && !s.related(g, a, b) {
						continue
					}
					if !s.check(1, next, b, 0, drop) {
						return roleFailure{"foreign", g, []int{a, b}}, true
					}
					if !pairs {
						continue
					}
					if !s.check(2, next, actor, b, drop) {
						return roleFailure{"left", g, []int{a, b}}, true
					}
					if !s.check(2, next, b, actor, drop) {
						return roleFailure{"right", g, []int{a, b}}, true
					}
					if next == g {
						continue // Neither endpoint nor the shared argument changes.
					}
					for c := range m.WorkerCount {
						if !s.charge() {
							return roleFailure{}, false
						}
						if !s.check(1, g, c, 0, nil) || !s.related(g, a, c) || !s.related(g, b, c) {
							continue
						}
						if !s.check(2, next, b, c, drop) {
							return roleFailure{"third", g, []int{a, b, c}}, true
						}
					}
				}
			}
		}
	}
	return roleFailure{}, true
}

// A failed trial can be repaired only by excluding its predecessor. Use the
// first surviving schema that does so on one of the actual premise positions.
func (s *selector) blocks(i int, f roleFailure) bool {
	switch s.pool[i].Arity {
	case 0:
		return !s.holds(i, f.shared, 0, 0)
	case 1:
		for _, a := range f.workers {
			if !s.holds(i, f.shared, a, 0) {
				return true
			}
		}
	case 2:
		for p, a := range f.workers {
			for q, b := range f.workers {
				if p != q && !s.holds(i, f.shared, a, b) {
					return true
				}
			}
		}
	}
	return false
}

func (s *selector) reduce(survivors []int) []int {
	var included [MaxCandidates]bool
	var trial []int
	for len(trial) < len(survivors) && s.Pairs < s.limit {
		failure, ok := s.scan(trial, nil)
		if !ok {
			break // Never replace a fixed point with a partial trial.
		}
		if failure.role == "" {
			kept := survivors[:0]
			for _, i := range survivors {
				if included[i] {
					kept = append(kept, i)
				}
			}
			return kept
		}
		blocker := -1
		for _, i := range survivors {
			if !included[i] && s.blocks(i, failure) {
				blocker = i
				break
			}
		}
		if blocker < 0 {
			s.Problem = "trial failure contradicts the checked candidate set"
			return nil
		}
		trial = append(trial, blocker)
		included[blocker] = true
	}
	return survivors
}
