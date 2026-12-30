package discovery

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// Search once for all proof plans. Count complete nonzero candidates and
// actual dot products, including early rejection at the first bad event.
func rankingSearch(m model) (vector, int, int) {
	var found vector
	var tried, products int
	directions(len(m.fields), 1, func(c vector, _ int) bool {
		tried++
		for _, d := range m.deltas {
			products++
			if dot(c, d) != 0 {
				return true
			}
		}
		found = c // stop before the buffer is reused
		return false
	})
	return found, tried, products
}

type rankingCost struct {
	name          string
	bytes, leaves int
}

// Keep tied plans in generation order. Process startup and file I/O are
// included in the observed checker time, never in the dominance predicate.
func rankingFront(checked []rankingCost) []string {
	var front []string
candidate:
	for _, p := range checked {
		for _, q := range checked {
			if q.bytes <= p.bytes && q.leaves <= p.leaves && (q.bytes < p.bytes || q.leaves < p.leaves) {
				continue candidate
			}
		}
		front = append(front, p.name)
	}
	return front
}

func TestRanking(t *testing.T) {
	m := requests(false)
	c, tried, products := rankingSearch(m)
	t.Logf("shared discovery: first nonzero {-1,0,1} direction=%v candidates=%d dot_products=%d", c, tried, products)
	if !slices.Equal(c, vector{1, -1, -1, -1}) {
		t.Fatalf("unexpected direction: %v", c)
	}

	// Vary only the last tactic, never the model, level or proposition.
	prefix, ok := strings.CutSuffix(m.certificate(c), m.cases()+" }\n")
	if !ok {
		t.Fatal("missing preservation tactic")
	}
	const stuck = "law conserved: stuck normal forms differ"
	var checked []rankingCost
	try := func(name, tactic string, leaves int, wantStatus int) {
		t.Helper()
		text := prefix + tactic + " }\n"
		start := time.Now()
		out, status := checkGT(t, text)
		t.Logf("%s certificate_bytes=%d preservation_leaves=%d recheck_wall=%s status=%d", name, len(text), leaves, time.Since(start), status)
		if status != wantStatus || (status == 1 && !strings.Contains(out, stuck)) || (status == 0 && out != "") {
			t.Fatalf("%s: unexpected check result %d: %s", name, status, out)
		}
		if status == 0 {
			checked = append(checked, rankingCost{name, len(text), leaves})
		}
	}

	// SPEC §6.5: shared alternatives and shorthand both split every event.
	// An outer Bool split duplicates all those leaves, not the level proof.
	n := len(m.events)
	reverse := m
	reverse.events = slices.Clone(m.events)
	slices.Reverse(reverse.events)
	try("unsplit", "refl", 1, 1) // cheapest but not a proof
	try("grouped", m.cases(), n, 0)
	try("reverse", reverse.cases(), n, 0)
	try("individual", "match e { "+strings.Join(m.events, " => refl | ")+" => refl }", n, 0)
	try("sign", "if s."+m.fields[0]+" < 0 { match e } else { match e }", 2*n, 0)
	front := rankingFront(checked)
	t.Logf("front before bare match: %v", front)
	if !slices.Equal(front, []string{"grouped", "reverse", "sign"}) {
		t.Fatalf("expected tied event orders and a shorter proof with more leaves, got %v", front)
	}

	try("bare", "match e", n, 0)
	front = rankingFront(checked)
	t.Logf("front across all checked plans: %v", front)
	if !slices.Equal(front, []string{"bare"}) {
		t.Fatalf("bare event split should dominate: %v", front)
	}
	if out, status := checkGT(t, requests(true).certificate(c)); status != 1 || !strings.Contains(out, stuck) {
		t.Fatalf("expected preservation failure after mutation: %s", out)
	}
}
