package conformance

import (
	"fmt"
	"math"
	"slices"
	"sort"
)

// IsValidMark rejects unspecified operations. Values and targets are
// intentionally optional: a bare operation is still an ordered checkpoint.
func IsValidMark(m Mark) bool { return (m.Kind == Read || m.Kind == Effect) && m.Name != "" }

// Compare enforces ordered reads and writes before comparing the final
// projection and optional upper bound. Missing evidence is not a mismatch.
func Compare(want, got Observation) (Difference, error) {
	if want.State == nil || got.State == nil || want.Cost != nil && got.Cost == nil {
		return Difference{}, ErrUnavailable
	}
	for k := range want.State {
		if _, ok := got.State[k]; !ok {
			return Difference{}, ErrUnavailable
		}
	}
	for _, marks := range [][]Mark{want.Marks, got.Marks} {
		for _, m := range marks {
			if !IsValidMark(m) {
				return Difference{}, ErrUnavailable
			}
		}
	}
	for i := range max(len(want.Marks), len(got.Marks)) {
		if i < len(want.Marks) && i < len(got.Marks) && want.Marks[i] == got.Marks[i] {
			continue
		}
		if i >= len(want.Marks) {
			return markDiff("UNEXPECTED", got.Marks[i]), nil
		}
		w := want.Marks[i]
		if i >= len(got.Marks) {
			return markDiff("MISSING", w), nil
		}
		g := got.Marks[i]
		if w.Kind != g.Kind || w.Name != g.Name {
			if !slices.Contains(got.Marks[i+1:], w) {
				return markDiff("MISSING", w), nil
			}
			if !slices.Contains(want.Marks[i+1:], g) {
				return markDiff("UNEXPECTED", g), nil
			}
			return Difference{Kind: "ORDER_MISMATCH", Operation: w.Name}, nil
		}
		switch {
		case w.Target != g.Target:
			return Difference{Kind: "WRONG_TARGET", Field: "target", Operation: w.Name}, nil
		case w.Stage != g.Stage:
			return Difference{Kind: "STAGE_MISMATCH", Field: "stage", Operation: w.Name}, nil
		case w.Kind == Read:
			return Difference{Kind: "OBSERVATION_MISMATCH", Field: "value", Operation: w.Name}, nil
		default:
			return Difference{Kind: "EFFECT_MISMATCH", Field: "value", Operation: w.Name}, nil
		}
	}
	var different []string
	for k, v := range want.State {
		if v != got.State[k] {
			different = append(different, k)
		}
	}
	if len(different) > 0 {
		sort.Strings(different)
		return Difference{Kind: "STATE_MISMATCH", Field: different[0]}, nil
	}
	if want.Cost != nil && *got.Cost > *want.Cost {
		return Difference{Kind: "COST_REGRESSION", Field: "calls"}, nil
	}
	return Difference{}, nil
}

func markDiff(kind string, m Mark) Difference {
	if m.Kind == Read {
		kind += "_OBSERVATION"
	} else {
		kind += "_EFFECT"
	}
	return Difference{Kind: kind, Operation: m.Name}
}

// Advance evaluates a declared expansion on a validated suite. It returns
// model edges in order, including edges to already visited rows. A grouped
// budget exists only when every constituent edge specifies one.
func (s *Suite) Advance(from int, events []string) (int, Observation, error) {
	if from < 0 || from >= len(s.Rows) {
		return 0, Observation{}, fmt.Errorf("invalid model state %d", from)
	}
	var want Observation
	var cost uint64
	budgeted := len(events) > 0
	for _, event := range events {
		idx := slices.Index(s.Alphabet, event)
		edges := s.Rows[from].Edges
		i, ok := slices.BinarySearchFunc(edges, idx, func(e Edge, id int) int { return e.Event - id })
		if idx < 0 || !ok {
			return 0, Observation{}, fmt.Errorf("unknown or disabled model event %q at state %d", event, from)
		}
		e := edges[i]
		if e.Cost == nil {
			budgeted = false
		} else if *e.Cost > math.MaxUint64-cost {
			return 0, Observation{}, fmt.Errorf("model cost overflow")
		} else {
			cost += *e.Cost
		}
		want.Marks = append(want.Marks, e.Marks...)
		from = e.To
	}
	if budgeted {
		want.Cost = &cost
	}
	want.State = s.Rows[from].State
	return from, want, nil
}
