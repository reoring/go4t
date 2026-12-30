package discovery

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

type exceptionHypothesis struct {
	c     vector
	held  int
	delta int64
}

func exceptionSearch(m model) (found []exceptionHypothesis, tried int) {
	directions(len(m.fields), 1, func(c vector, _ int) bool {
		tried++
		// Evaluate all leave-one-out splits together. Only a sole nonzero
		// projection can be held out while every training event preserves c.
		held := -1
		var delta int64
		for e, row := range m.deltas {
			d := dot(c, row)
			if d == 0 {
				continue
			}
			if held >= 0 {
				return true
			}
			held, delta = e, d
		}
		if held >= 0 {
			found = append(found, exceptionHypothesis{slices.Clone(c), held, delta})
		}
		return true
	})
	return found, tried
}

func exceptionCheck(t *testing.T, m model, h exceptionHypothesis) {
	t.Helper()
	// Every event is enabled at entry. If the empty prefix satisfies the
	// level and this one step leaves it, no shorter witness exists.
	event := m.events[h.held]
	next := slices.Clone(m.start)
	for i, d := range m.deltas[h.held] {
		next[i] += d
	}
	before, after := dot(h.c, m.start), dot(h.c, next)
	if before == after || after-before != h.delta {
		t.Fatalf("%v via %s: %d -> %d, expected nonzero delta %d", h.c, event, before, after, h.delta)
	}

	// Quantify over all states for each retained event on the original model.
	var b strings.Builder
	b.WriteString(m.source())
	b.WriteString(m.observation(h.c))
	fmt.Fprintf(&b, "law level() { measure(initial()) == %s } proof { refl }\n", literal(before))
	for i, e := range m.events {
		if i != h.held {
			fmt.Fprintf(&b, "law unchanged%d(s State) { measure(step(s, %s)) == measure(s) } proof { refl }\n", i, e)
		}
	}
	fmt.Fprintf(&b, "law change(s State) { measure(step(s, %s)) == measure(s) + %s } proof { refl }\n", event, literal(h.delta))
	fmt.Fprintf(&b, "law witness() { measure(step(initial(), %s)) == %s } proof { refl }\n", event, literal(after))
	if out, status := checkGT(t, b.String()); status != 0 {
		t.Fatalf("%v except %s: %s", h.c, event, out)
	}
	if out, status := checkGT(t, m.certificate(h.c)); status != 1 || !strings.Contains(out, "law conserved: stuck normal forms differ") {
		t.Fatalf("%v including %s: expected failed conservation, got %s", h.c, event, out)
	}
	t.Logf("c=%v shortest witness %v --%s--> %v: %d -> %d (delta %+d); %d event laws, %d bytes", h.c, m.start, event, next, before, after, h.delta, len(m.events), b.Len())
}

func TestException(t *testing.T) {
	renamed := requests(true)
	renamed.fields = []string{"w", "x", "y", "z"}
	renamed.events = []string{"North", "East", "South", "West"}
	shifted := requests(true)
	shifted.start = vector{math.MaxInt64, 1, -5, 3} // Both signs of change can wrap.
	for _, tc := range []struct {
		name    string
		m       model
		mutated bool
	}{
		{"normal", requests(false), false},
		{"mutated", requests(true), true},
		{"renamed", renamed, true},
		{"nonzero", shifted, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			found, tried := exceptionSearch(tc.m)
			t.Logf("%d signed ternary directions modulo sign, %d competing hypotheses; no inference of intent", tried, len(found))
			// Even the normal model has exceptions for other observations.
			want := [4]int{3, 3, 3, 0}
			if tc.mutated {
				want = [4]int{1, 1, 1, 1}
			}
			byEvent := [...]vector{{1, 0, 0, 0}, {1, -1, 0, -1}, {0, 0, 0, 1}, {1, -1, -1, -1}}
			var counts [4]int
			for _, h := range found {
				counts[h.held]++
				if tc.mutated && !slices.Equal(h.c, byEvent[h.held]) {
					t.Fatalf("held out %s: got %v, want %v", tc.m.events[h.held], h.c, byEvent[h.held])
				}
				exceptionCheck(t, tc.m, h)
			}
			if counts != want {
				t.Fatalf("alternatives by held-out event: got %v, want %v", counts, want)
			}
		})
	}
}
