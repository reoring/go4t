package symbolic

import (
	"slices"
	"strings"
	"testing"
)

func refNamed(t *testing.T, pool []refPredicate, name string) refPredicate {
	t.Helper()
	for _, p := range pool {
		if p.name == name {
			return p
		}
	}
	t.Fatalf("missing predicate %q", name)
	return refPredicate{}
}

func refCoarse(t *testing.T, m *refModel) []refEdge {
	t.Helper()
	g := m.graph(nil, m.file == generationFile)
	_, path := g.search()
	r := m.replay(nil, path)
	if !slices.Equal(r.word, []string{"Issue", "Deliver"}) || r.unsafe || r.mismatch != 1 {
		t.Fatalf("expected spurious Issue Deliver, got %v replay %+v", path, r)
	}
	return path
}

func TestRefinementGeneration(t *testing.T) {
	healthy := refLoad(t, generationFile, false)
	refCoarse(t, healthy)
	if got := healthy.refine(t, "fields", 1); got.status != "CLOSED" || got.local != 1 || len(got.view) != 0 {
		t.Fatalf("local correlation alone should suffice: %+v", got)
	}
	faulty := refLoad(t, generationFile, true)
	path := refCoarse(t, faulty)
	if got := faulty.refine(t, "fields", 2); got.status != "UNKNOWN: no separating predicate" || got.local != 0 {
		t.Fatalf("lost equality vocabulary: %+v", got)
	}
	if got := faulty.refine(t, "preimage", 0); got.status != "UNKNOWN: budget" || len(got.view) != 0 {
		t.Fatalf("zero refinement budget: %+v", got)
	}
	got := faulty.refine(t, "preimage", 1)
	if got.status != "COUNTEREXAMPLE" || got.local != 0 || len(got.view) != 1 ||
		got.view[0].name != "s.current == s.request" || !strings.HasPrefix(got.view[0].origin, "source ") ||
		!slices.Equal(got.word, []string{"Issue", "Advance", "Deliver"}) || faulty.graph(got.view, true).survives(path, 0) {
		t.Fatalf("did not replace spurious path by stale delivery: %+v", got)
	}
	s := healthy.initial
	for _, e := range got.word {
		s = healthy.next(s, e)
	}
	if healthy.holds(healthy.bad, s) || s[4].(bool) {
		t.Fatalf("healthy replay sent stale request: %v", s)
	}
}

// A path to Delivered, not a claim about safety. Equality cannot tell which
// Stale states are one tick away from Fresh. Use the *whole* observation
// suffix, not a hand-coded distance predicate.
func TestRefinementComposedAdvance(t *testing.T) {
	m := refLoad(t, generationFile, false)
	view := []refPredicate{refNamed(t, m.source, "s.current == s.request")}
	g := m.graph(view, false)
	fresh, stale := refBlock{"Open", 1}, refBlock{"Open", 0}
	path := []refEdge{
		{g.start, "Issue", fresh}, {fresh, "Advance", stale}, {stale, "Advance", fresh},
		{fresh, "Deliver", refBlock{base: "Delivered"}},
	}
	r := m.replay(view, path)
	if !g.survives(path, len(view)) || r.unsafe || r.mismatch != 2 || len(g.support[path[r.mismatch]]) == 0 {
		t.Fatalf("expected incompatible but locally feasible Advance: %+v", r)
	}
	if _, ok := m.choose(t, g, view, path, r, m.source); ok {
		t.Fatal("source guards unexpectedly separated Stale")
	}
	post := refNamed(t, m.source, "s.sent")
	derived := m.preimages(t, post.x, r.word[r.mismatch:]...)
	p, ok := m.choose(t, g, view, path, r, append(slices.Clip(m.source), derived...))
	if !ok || p.name != "s.current + 1 == s.request" || p.origin != "pre[Advance Deliver]" {
		t.Fatalf("expected a new arithmetic preimage: %+v", p)
	}
	trial := append(view, p)
	if m.graph(trial, false).survives(path, len(view)) || m.replay(trial, path).unsafe {
		t.Fatal("preimage did not rule out the old state path while keeping the word safe")
	}
	// The same wrong turn can be followed by a real violation. Every edge
	// exists, including the absorbing suffix, but replay must stop at Deliver.
	faulty := refLoad(t, generationFile, true)
	bad := refBlock{base: "Bad"}
	path = append(path[:3], refEdge{fresh, "Advance", stale}, refEdge{stale, "Deliver", bad}, refEdge{bad, "Revoke", bad})
	witness := faulty.replay(view, path)
	if !faulty.graph(view, false).survives(path, len(view)) || witness.mismatch != 2 || !witness.unsafe ||
		!slices.Equal(witness.word, []string{"Issue", "Advance", "Advance", "Advance", "Deliver"}) {
		t.Fatalf("early mismatch hid or extended a genuine violation: %+v", witness)
	}
	// The same word still reaches Bad through another intermediate block.
	// This is a diagnostic comparison only: the concrete failure takes priority.
	alternative := slices.Clone(path)
	alternative[2].to, alternative[3].from = stale, stale
	split := faulty.graph(trial, false)
	if split.survives(path, len(view)) || !split.survives(alternative, len(view)) {
		t.Fatal("progress must separate two state paths with the same word and endpoint")
	}
	t.Logf("C mismatch=%d but first unsafe concrete prefix=%v", witness.mismatch, witness.word)
}

func TestRefinementDelivery(t *testing.T) {
	m := refLoad(t, deliveryFile, false)
	if got := m.refine(t, "source", 2); got.status != "UNKNOWN: budget" || len(got.view) != 2 {
		t.Fatalf("partial delivery search: %+v", got)
	}
	atoms := m.refine(t, "source", 3)
	pre := m.refine(t, "preimage", 1)
	if atoms.status != "CLOSED" || len(atoms.view) != 3 || pre.status != "CLOSED" || len(pre.view) != 1 || pre.view[0].name != "pre[Arrive]" {
		t.Fatalf("source vs composite split: %+v / %+v", atoms, pre)
	}
}

// The caller may submit this expression for a separate proof. Search neither
// establishes that proof nor obtains its candidate from the proof generator.
func reservationPredicate(t *testing.T) string {
	t.Helper()
	m := refLoad(t, refReservationFile, false)
	path := refCoarse(t, m)
	if got := m.refine(t, "source", 2); got.status != "UNKNOWN: no separating predicate" {
		t.Fatalf("reservation unexpectedly solved by initial guards: %+v", got)
	}
	got := m.refine(t, "preimage", 1)
	if got.status != "CLOSED" || len(got.view) != 1 || got.view[0].origin != "pre[Deliver]" || m.graph(got.view, false).survives(path, 0) {
		t.Fatalf("failed to learn reservation from Deliver: %+v", got)
	}
	p := got.view[0]
	if slices.ContainsFunc(m.source, func(q refPredicate) bool { return q.name == p.name }) {
		t.Fatalf("reservation predicate already present in source: %s", p.name)
	}
	return p.name
}

func TestRefinementReservation(t *testing.T) {
	learned := reservationPredicate(t)
	if learned != "s.current + 1 == s.request" {
		t.Fatalf("wrong reservation expression %q", learned)
	}
	m := refLoad(t, refReservationFile, false)
	path := refCoarse(t, m)
	old := refNamed(t, m.source, "s.current == s.request")
	if !m.graph([]refPredicate{old}, false).survives(path, 0) {
		t.Fatal("irrelevant equality appears to eliminate the stale reservation path")
	}
	// Independently try deleting a distracting source guard, a duplicate and
	// the learned test. Re-close the graph on each smaller view, not just the
	// word that triggered refinement.
	p := refNamed(t, m.preimages(t, m.bad, "Deliver"), learned)
	view := []refPredicate{old, p, p}
	for i := 0; i < len(view); {
		trial := slices.Delete(slices.Clone(view), i, i+1)
		if _, bad := m.graph(trial, false).search(); bad == nil {
			view = trial
		} else {
			i++
		}
	}
	if len(view) != 1 || view[0].name != learned {
		t.Fatalf("unexpected reduced predicates: %v", view)
	}
	t.Logf("C reservation: discarded irrelevant source split and duplicate; 3 -> %d predicate: %s", len(view), learned)
}
