package reach

import (
	"context"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

// Both publication paths end in exactly the same state AND memory. A check
// after the update, or merging without the breach bit, loses this conflict.
func TestHistoryPriorEdgeAndBreachBit(t *testing.T) {
	m := temporal.Model[bool]{
		Names:   []string{"Publish", "Grant", "Denied"},
		Allowed: func(live bool, i int) bool { return !live && i != 2 },
		Step: func(live bool, i int) bool {
			if live || i == 2 {
				t.Fatal("executed a disallowed event")
			}
			return i == 0
		},
	}
	h := Monitor[bool, bool]{
		Scope: "prior", Initial: func() bool { return false },
		Update: func(bool, bool, int, bool) bool { return true },
		Valid:  func(prior, before bool, i int, after bool) bool { return !after || prior },
		Facts:  []HistoryFact[bool, bool]{{Name: "receipt", Cost: 1, Value: func(h, s bool) bool { return h }}},
	}
	search := func(limits verify.Limits) HistoryReport {
		return SearchHistory(context.Background(), m, h, limits)
	}
	r := search(verify.Limits{States: 4, Depth: -1})
	if r.Traversal != verify.Exhaustive || r.Status != Violated || r.Success() || r.States != 4 || r.Edges != 4 ||
		r.Witness == nil || !slices.Equal(r.Witness.Events, []string{"Publish"}) || r.Projection != "INSUFFICIENT" ||
		len(r.Pairs) != 1 || !slices.Equal(r.Pairs[0].Left, []string{"Grant", "Publish"}) || !slices.Equal(r.Pairs[0].Right, []string{"Publish"}) ||
		r.Refinement == nil || r.Refinement.Complete || r.Refinement.Bounded || r.RefinementError != "" {
		t.Fatalf("lost prior breach or invented a separating field: %+v", r)
	}
	for _, limits := range []verify.Limits{{Depth: 0}, {Depth: 1}, {Depth: -1, States: 1}} {
		r := search(limits)
		if r.Traversal != verify.Bounded || r.Success() || r.Reason == "" || r.Refinement != nil || r.Projection != "UNKNOWN" {
			t.Fatalf("claimed closure with %+v: %+v", limits, r)
		}
		if limits.Depth == 0 {
			if r.Status != Bounded || r.Witness != nil || r.Edges != 0 {
				t.Fatalf("checked an edge at depth zero: %+v", r)
			}
		} else if r.Status != Violated || r.Witness == nil || !slices.Equal(r.Witness.Events, []string{"Publish"}) {
			t.Fatalf("lost a checked edge at cutoff: %+v", r)
		}
	}
}

func TestHistoryAdmissionAndCredit(t *testing.T) {
	m := temporal.Model[int]{
		Names:   []string{"Attempt"},
		Step:    func(s, i int) int { return 1 },
		Taken:   func(s, i, next int) bool { return false },
		Enabled: func(s, i int) bool { return false },
	}
	h := Monitor[int, bool]{
		Scope: "attempt", Initial: func() bool { return false },
		Update: func(h bool, s, i, next int) bool { return h },
		Valid:  func(h bool, s, i, next int) bool { return s == next },
	}
	limits := verify.Limits{Depth: -1}
	r := SearchHistory(context.Background(), m, h, limits)
	if r.Status != Violated || r.Success() || r.Projection != "SUFFICIENT" || r.Taken != 0 || r.Edges != 2 || r.Witness == nil {
		t.Fatalf("skipped an uncredited edge or mistook observability for safety: %+v", r)
	}
	m.Enabled = func(s, i int) bool { return true }
	r = SearchHistory(context.Background(), m, h, limits)
	if r.Traversal != verify.Unknown || r.Status != Unknown || r.Reason == "" || r.Witness != nil {
		t.Fatalf("accepted inconsistent admission/credit policy: %+v", r)
	}
}

func TestHistoryLifecycle(t *testing.T) {
	type key struct{ target, generation int }
	type event struct {
		name    string
		key     key
		success bool
	}
	const (
		grant = iota
		failed
		other
		stale
		restart
		revoke
		reset
		lost
		publish
	)
	scope := key{7, 2}
	events := []event{
		{"Approve", scope, true}, {"FailedApproval", scope, false}, {"OtherTarget", key{8, 2}, true},
		{"OldGeneration", key{7, 1}, true}, {"Restart", scope, true}, {"Revoke", scope, true},
		{"Reset", scope, true}, {"LoseRecord", scope, true}, {"Publish", scope, true},
	}
	names := make([]string, len(events))
	for i, e := range events {
		names[i] = e.name
	}
	type state struct {
		position int
		approved bool
		live     bool
	}
	const (
		missing = iota
		absent
		granted
	)
	h := Monitor[state, int]{
		Scope: "article", Known: func(h int) bool { return h != missing },
		Valid: func(h int, before state, i int, after state) bool {
			if h == missing {
				t.Fatal("used a missing record to decide validity")
			}
			return before.live || !after.live || h == granted
		},
		Update: func(h int, before state, i int, after state) int {
			e := events[i]
			switch {
			case e.key != scope:
				return h
			case i == lost:
				return missing
			case i == revoke || i == reset:
				return absent
			case !before.approved && after.approved:
				return granted
			}
			return h
		},
	}
	for _, tc := range []struct {
		name  string
		start int
		path  []int
		want  Status
	}{
		{"durable restart", absent, []int{grant, restart, publish}, Satisfied},
		{"restart cannot grant", absent, []int{restart, publish}, Violated},
		{"revoke then restart", absent, []int{grant, revoke, restart, publish}, Violated},
		{"return to origin", absent, []int{grant, reset, publish}, Violated},
		{"other target", absent, []int{other, publish}, Violated},
		{"earlier generation", absent, []int{stale, publish}, Violated},
		{"failed approval", absent, []int{failed, publish}, Violated},
		{"already live", absent, []int{grant, publish, revoke, publish}, Satisfied},
		{"missing on restart", missing, []int{restart, publish}, Unknown},
		{"lost record", absent, []int{grant, lost, restart, publish}, Unknown},
		{"recovery cannot certify the past", missing, []int{grant, publish}, Unknown},
		{"known breach after recovery", missing, []int{grant, revoke, publish}, Violated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := temporal.Model[state]{
				Names: names,
				Allowed: func(s state, i int) bool {
					return s.position < len(tc.path) && tc.path[s.position] == i
				},
				Taken: func(_ state, i int, _ state) bool { return events[i].success },
				Step: func(s state, i int) state {
					s.position++
					switch i {
					case grant, failed, other, stale:
						s.approved = events[i].success
					case reset:
						s.approved = false
					case publish:
						s.live = true
					}
					return s
				},
			}
			h.Initial = func() int { return tc.start }
			r := SearchHistory(context.Background(), m, h, verify.Limits{Depth: -1})
			if r.Traversal != verify.Exhaustive || r.Status != tc.want || r.Success() != (tc.want == Satisfied) || r.Edges != uint64(len(tc.path)) {
				t.Fatalf("wrong history result: %+v", r)
			}
			if tc.want == Violated {
				if r.Witness == nil || len(r.Witness.Events) != len(tc.path) || r.Witness.Events[len(tc.path)-1] != "Publish" {
					t.Fatalf("wrong violating edge: %+v", r.Witness)
				}
			} else if r.Witness != nil {
				t.Fatalf("fabricated violation: %+v", r.Witness)
			}
			if tc.want == Unknown && (r.UnknownStates == 0 || r.UnknownWitness == nil || r.Projection != "UNKNOWN") {
				t.Fatalf("missing unknown evidence: %+v", r)
			}
			if slices.Contains(tc.path, failed) && r.Taken != r.Edges-1 {
				t.Fatalf("credited failed approval: %+v", r)
			}
		})
	}
}

func TestHistoryReplayDriftAndCancellation(t *testing.T) {
	m := temporal.Model[int]{Names: []string{"Bad", "Good"}, Step: func(s, i int) int { return 1 }}
	h := Monitor[int, int]{
		Scope: "replay", Initial: func() int { return 0 }, Update: func(h, s, i, after int) int { return h },
		Valid: func(h, s, i, after int) bool { return i != 0 },
	}
	limits := verify.Limits{Depth: -1}
	for _, drift := range []int{0, 1} {
		// Change only a reset edge, not any later expansion. The clean
		// prefix must be replayed too, not just the direct violation.
		model := m
		seen := false
		model.Step = func(s, i int) int {
			if s == 0 && i == drift {
				if seen {
					return 2
				}
				seen = true
			}
			return 1
		}
		r := SearchHistory(context.Background(), model, h, limits)
		if r.Traversal != verify.Unknown || r.Status != Unknown || r.Witness != nil || len(r.Pairs) != 0 || r.Reason == "" {
			t.Fatalf("accepted drift on %s: %+v", model.Names[drift], r)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Step = func(s, i int) int {
		if i == 1 {
			cancel()
		}
		return 1
	}
	r := SearchHistory(ctx, m, h, limits)
	if r.Traversal != verify.Bounded || r.Status != Violated || r.Witness == nil || !slices.Equal(r.Witness.Events, []string{"Bad"}) || r.Refinement != nil {
		t.Fatalf("lost confirmed violation or claimed closure: %+v", r)
	}
}

func TestHistoryContrastLimit(t *testing.T) {
	m := temporal.Model[int]{Names: []string{"Advance", "Breach"}, Step: func(s, i int) int { return 0 }}
	h := Monitor[int, int]{
		Scope: "many", Initial: func() int { return 0 },
		Update: func(h, s, i, after int) int { return min(h+1, 100) },
		Valid:  func(h, s, i, after int) bool { return i == 0 },
		Facts:  []HistoryFact[int, int]{{Name: "parity", Cost: 1, Value: func(h, s int) bool { return h%2 == 0 }}},
	}
	r := SearchHistory(context.Background(), m, h, verify.Limits{Depth: -1})
	if r.Status != Violated || r.Traversal != verify.Exhaustive || !r.PairsBounded || len(r.Pairs) == 0 || r.Refinement != nil || r.Projection != "INSUFFICIENT" {
		t.Fatalf("pair limit altered the check or leaked a partial cover: %s %s pairs=%d bounded=%v", r.Status, r.Traversal, len(r.Pairs), r.PairsBounded)
	}
}
