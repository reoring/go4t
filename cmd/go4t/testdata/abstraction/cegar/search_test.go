// Staged beside the emitted model in a private module by TestCEGAR.
package cegar

import (
	"slices"
	"testing"

	m "go4trun/model"
)

type edge struct {
	From  m.Block
	Event m.Event
	To    m.Block
}

// Close the reachable may graph, retaining the first (shortest) path to
// each block. No trace (nil) means safe; an empty trace violates at start.
func violation(t *testing.T, v m.View, faulty bool) []edge {
	queue := []m.Block{m.Start()}
	pred := map[m.Block]edge{m.Start(): {}}
	edges := 0
	// Visit newly enqueued blocks as well as the initial one.
	for i := 0; i < len(queue); i++ {
		a := queue[i]
		for _, e := range [...]m.Event{m.EventIssue, m.EventRevoke, m.EventDeliver, m.EventZero, m.EventOne} {
			for _, b := range [...]m.Block{m.BlockClear, m.BlockPending, m.BlockExpired, m.BlockBad} {
				if !m.May(a, e, b, v, faulty) {
					continue
				}
				edges++
				if _, seen := pred[b]; !seen {
					pred[b] = edge{a, e, b}
					queue = append(queue, b)
				}
			}
		}
	}
	t.Logf("view=%+v reachable=%v may edges=%d", v, queue, edges)
	for _, b := range queue {
		if !m.SafeBlock(b) {
			path := []edge{}
			for b != m.Start() {
				path = append(path, pred[b])
				b = pred[b].From
			}
			slices.Reverse(path)
			return path
		}
	}
	return nil
}

// Pick one unused predicate separating the real prefix from *all* hidden
// controls that can take the failed edge. Only the phase affects projection
// or delivery, so we can keep the prefix's history fixed. Try Queued first:
// distinguishing it cannot rule out a hidden Stale on a spurious Deliver.
func split(t *testing.T, v m.View, faulty bool, prefix m.State, failed edge) m.View {
	for _, trial := range [...]m.View{{Queued: true, Stale: v.Stale}, {Queued: v.Queued, Stale: true}} {
		if trial == v {
			continue
		}
		var support []m.Phase
		for _, p := range [...]m.Phase{m.PhaseIdle, m.PhaseQueued, m.PhaseStale, m.PhaseLeaked} {
			other := prefix
			other.Phase = p
			if m.Project(other, v) != failed.From || m.Project(m.Step(other, failed.Event, faulty), v) != failed.To {
				continue
			}
			if m.Project(other, trial) == m.Project(prefix, trial) {
				support = nil
				break
			}
			support = append(support, p)
		}
		if len(support) > 0 {
			t.Logf("split %v from enabling phases %v: %+v -> %+v", prefix.Phase, support, v, trial)
			return trial
		}
	}
	return v
}

func search(t *testing.T, faulty bool, budget int) (string, m.View, []m.Event) {
	var v m.View
refine:
	for round := 0; ; round++ {
		path := violation(t, v, faulty)
		if path == nil {
			return "SAFE", v, nil
		}
		s := m.Initial()
		word := make([]m.Event, 0, len(path))
		for _, arc := range path {
			word = append(word, arc.Event)
			next := m.Step(s, arc.Event, faulty)
			if got := m.Project(next, v); got != arc.To {
				t.Logf("spurious path %v: replay %v reached %v (%v), not %v", path, word, next, got, arc.To)
				if round == budget {
					t.Log("refinement budget exhausted")
					return "UNKNOWN", v, nil
				}
				trial := split(t, v, faulty, s, arc)
				if trial == v {
					t.Log("no separating predicate")
					return "UNKNOWN", v, nil
				}
				v = trial
				continue refine
			}
			s = next
		}
		if m.Safe(s) {
			// Reflection is one-way; a bad block alone is not a witness.
			t.Logf("replay %v ended in a safe member of a bad block", word)
			return "UNKNOWN", v, nil
		}
		t.Logf("concrete replay %v reached unsafe %v", word, s)
		return "COUNTEREXAMPLE", v, word
	}
}

func TestCEGARSearch(t *testing.T) {
	// Construct each one-hot word and its complement by ordinary events.
	// The shift register has 2^64 reachable values, not 64 sampled states
	// used as a stand-in for the containment proof.
	for bit := range 64 {
		for _, word := range [...]uint64{1 << bit, ^(uint64(1) << bit)} {
			s := m.Step(m.Initial(), m.EventIssue, false)
			for i := 63; i >= 0; i-- {
				e := m.EventZero
				if word&(1<<i) != 0 {
					e = m.EventOne
				}
				s = m.Step(s, e, false)
			}
			if s.Phase != m.PhaseQueued || uint64(s.History) != word {
				t.Fatalf("writing %#x reached %v", word, s)
			}
		}
	}
	t.Log("4 phases x 2^64 histories, 5 events; replayed 64 independent bits and complements, not the product")

	for _, tc := range []struct {
		faulty bool
		budget int
		want   string
		view   m.View
	}{
		{false, 0, "UNKNOWN", m.View{}},
		{false, 1, "SAFE", m.View{Stale: true}},
		{true, 1, "UNKNOWN", m.View{Stale: true}},
		{true, 2, "COUNTEREXAMPLE", m.View{Queued: true, Stale: true}},
	} {
		t.Logf("faulty=%t refinement budget=%d", tc.faulty, tc.budget)
		verdict, v, word := search(t, tc.faulty, tc.budget)
		t.Logf("%s view=%+v witness=%v", verdict, v, word)
		if verdict != tc.want || v != tc.view {
			t.Fatalf("expected %s at %+v", tc.want, tc.view)
		}
		if verdict == "COUNTEREXAMPLE" {
			if !slices.Equal(word, []m.Event{m.EventIssue, m.EventRevoke, m.EventDeliver}) {
				t.Fatalf("unexpected witness %v", word)
			}
			s := m.Initial()
			for _, e := range word {
				s = m.Step(s, e, false)
			}
			if !m.Safe(s) {
				t.Fatalf("healthy control also unsafe at %v", s)
			}
			t.Logf("healthy replay %v reached safe %v", word, s)
		}
	}
}
