// Staged beside the emitted generation model by TestGeneration.
package generation

import (
	"math"
	"slices"
	"testing"

	m "go4trun/model"
)

func TestGenerationExactness(t *testing.T) {
	for _, pair := range []struct{ current, near, far int64 }{
		{10, 11, 20},
		{math.MaxInt64, math.MinInt64, 0},
	} {
		for _, request := range []int64{pair.near, pair.far} {
			// The checked history equations compress the two runs of Advance.
			n := pair.current - request
			s := m.Waiting(request, n)
			if s.Current != pair.current || s.Request != request || m.Project(s, true) != m.BlockStale {
				t.Fatalf("expected a stale pending request: %+v", s)
			}
			copy := m.Step(s, m.EventIssue, false)
			if copy.Current != s.Current || copy.Request != s.Current || m.Project(copy, true) != m.BlockFresh {
				t.Fatalf("Issue did not copy current: %+v -> %+v", s, copy)
			}
			next := m.Step(s, m.EventAdvance, false)
			want := m.BlockStale
			if request == pair.near {
				want = m.BlockFresh
			}
			sent := m.Step(next, m.EventDeliver, false).Sent
			if next.Current != pair.current+1 || next.Request != request || m.Project(next, true) != want ||
				!m.May(m.BlockStale, m.EventAdvance, want, true, false) || sent != (request == pair.near) {
				t.Fatalf("Advance from %+v: got %+v then sent=%t, want %v", s, next, sent, want)
			}
			t.Logf("Advance^%d Issue Advance^%d: (%d,%d) Stale; Issue -> Fresh, Advance -> (%d,%d) %v, Deliver sent=%t",
				uint64(request), uint64(n), s.Current, s.Request, next.Current, next.Request, want, sent)
		}
	}
}

type generationEdge struct {
	from  m.Block
	event m.Event
	to    m.Block
}

// Close the finite relation. A shortest Abstract path is a candidate only;
// both the projected prefix and the concrete safety check must replay.
func generationRound(t *testing.T, refined, faulty bool) (string, []m.Event) {
	queue := []m.Block{m.Start()}
	pred := map[m.Block]generationEdge{m.Start(): {}}
	edges, branching := 0, 0
	for i := 0; i < len(queue); i++ {
		a := queue[i]
		for _, e := range [...]m.Event{m.EventIssue, m.EventRevoke, m.EventAdvance, m.EventDeliver} {
			degree := 0
			for _, b := range [...]m.Block{m.BlockClear, m.BlockOpen, m.BlockFresh, m.BlockStale, m.BlockDelivered, m.BlockBad} {
				if !m.May(a, e, b, refined, faulty) {
					continue
				}
				degree++
				if _, seen := pred[b]; !seen {
					pred[b] = generationEdge{a, e, b}
					queue = append(queue, b)
				}
			}
			if degree == 0 {
				t.Fatalf("missing successors for %v/%v", a, e)
			}
			edges += degree
			if degree > 1 {
				branching++
			}
		}
	}
	t.Logf("faulty=%t equality=%t reachable=%d %v may edges=%d nondeterministic rows=%d", faulty, refined, len(queue), queue, edges, branching)
	for _, b := range queue {
		if m.SafeBlock(b) {
			continue
		}
		var path []generationEdge
		for b != m.Start() {
			path = append(path, pred[b])
			b = pred[b].from
		}
		slices.Reverse(path)
		s := m.Initial(0)
		word := make([]m.Event, 0, len(path))
		for _, arc := range path {
			word = append(word, arc.event)
			next := m.Step(s, arc.event, faulty)
			if got := m.Project(next, refined); got != arc.to {
				// Bad is visible in both views. Check that exposing equality
				// at this prefix actually removes the alleged violation.
				if refined || arc.to != m.BlockBad || m.May(m.Project(s, true), arc.event, arc.to, true, faulty) {
					t.Fatalf("generation equality did not resolve spurious %v from %+v", arc, s)
				}
				t.Logf("UNKNOWN without refinement: spurious %v; prefix %+v, got %v not %v; split %v by current == request", path, s, got, arc.to, arc.from)
				return "UNKNOWN", word
			}
			s = next
		}
		if m.Safe(s) || !s.Sent || s.Revoked || s.Current == s.Request {
			t.Fatalf("not a concrete stale transmission: %v -> %+v", word, s)
		}
		t.Logf("COUNTEREXAMPLE replay %v -> %+v", word, s)
		return "COUNTEREXAMPLE", word
	}
	t.Log("SAFE by closure and containment, not an exact quotient")
	return "SAFE", nil
}

func TestGenerationSearch(t *testing.T) {
	for _, faulty := range []bool{false, true} {
		s := m.Initial(0)
		issued := m.Step(s, m.EventIssue, faulty)
		revoked := m.Step(issued, m.EventRevoke, faulty)
		if m.Step(s, m.EventDeliver, faulty).Sent || !m.Step(issued, m.EventDeliver, faulty).Sent ||
			!revoked.Pending || !revoked.Revoked || m.Step(revoked, m.EventDeliver, faulty).Sent {
			t.Fatalf("pending/revocation controls failed for faulty=%t", faulty)
		}
		if verdict, word := generationRound(t, false, faulty); verdict != "UNKNOWN" || !slices.Equal(word, []m.Event{m.EventIssue, m.EventDeliver}) {
			t.Fatalf("expected a spurious coarse path, got %s %v", verdict, word)
		}
		verdict, word := generationRound(t, true, faulty)
		if !faulty {
			if verdict != "SAFE" {
				t.Fatalf("guarded model: %s %v", verdict, word)
			}
			continue
		}
		if verdict != "COUNTEREXAMPLE" || !slices.Equal(word, []m.Event{m.EventIssue, m.EventAdvance, m.EventDeliver}) {
			t.Fatalf("unguarded model: %s %v", verdict, word)
		}
		for _, e := range word {
			s = m.Step(s, e, false)
		}
		if !m.Safe(s) || s.Sent {
			t.Fatalf("guarded replay did not reject stale request: %+v", s)
		}
		t.Logf("guarded replay %v -> %+v", word, s)
	}
}
