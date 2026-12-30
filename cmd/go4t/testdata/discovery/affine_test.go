package discovery

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

// One row per output: bias followed by coefficients of the OLD fields.
type affineMap []vector

func (a affineMap) apply(s vector) vector {
	next := make(vector, len(a))
	for i, row := range a {
		next[i] = row[0] + dot(row[1:], s)
	}
	return next
}

func affineSource(m model, maps []affineMap) string {
	var fields, start []string
	for i, f := range m.fields {
		fields = append(fields, f+": Int")
		start = append(start, literal(m.start[i]))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "package discovery\ntype State = {%s}\ntype Event = %s\n", strings.Join(fields, ", "), strings.Join(m.events, " | "))
	fmt.Fprintf(&b, "func initial() State { State(%s) }\nfunc step(s State, e Event) State {\n  match e {\n", strings.Join(start, ", "))
	for i, a := range maps {
		var outputs []string
		for _, row := range a {
			terms := []string{literal(row[0])}
			for j, w := range row[1:] {
				if w != 0 {
					terms = append(terms, literal(w)+" * s."+m.fields[j])
				}
			}
			outputs = append(outputs, strings.Join(terms, " + "))
		}
		fmt.Fprintf(&b, "    %s => State(%s)\n", m.events[i], strings.Join(outputs, ", "))
	}
	return b.String() + "  }\n}\n"
}

// Only a depth-one filter. Keep one sign per nonzero direction, but never
// divide out a common factor: it need not be a unit in wrapping Int.
func affineFilter(start vector, maps []affineMap, bound int64) ([]vector, int) {
	samples := make([]vector, len(maps))
	for i, a := range maps {
		samples[i] = a.apply(start)
	}
	var candidates []vector
	tried := 0
	directions(len(start), bound, func(c vector, _ int) bool {
		tried++
		level := dot(c, start)
		for _, s := range samples {
			if dot(c, s) != level {
				return true
			}
		}
		candidates = append(candidates, slices.Clone(c))
		return true
	})
	return candidates, tried
}

func TestAffine(t *testing.T) {
	m := model{
		fields: []string{"slot", "stamp", "clock"},
		start:  vector{0, 7, math.MaxInt64},
		events: []string{"Load", "Shift", "Clear"},
	}
	maps := []affineMap{
		{{0, 0, 0, 1}, {7, 0, 0, 2}, {1, 0, 0, 1}}, // copy clock, then wrap it
		{{1, 1, 0, 0}, {9, 2, 0, 0}, {0, 0, 0, 1}},
		{{0, 0, 0, 0}, {7, 0, 0, 0}, {0, 0, 0, 0}},
	}
	const bound = 2
	got, tried := affineFilter(m.start, maps, bound)
	if len(got) != 1 || !slices.Equal(got[0], vector{2, -1, 0}) {
		t.Fatalf("unexpected affine candidates: %v", got)
	}
	c := got[0]
	level := dot(c, m.start)
	t.Logf("depth 1, |coefficient| <= %d, %d directions up to sign, %d survivor: %v dot %v == %d", bound, tried, len(got), c, m.fields, level)

	// Stronger than preservation: every event establishes this level even
	// off the reachable set. The zero state witnesses non-conservation.
	base := "law level() { measure(initial()) == " + literal(level) + " } proof { refl }\n"
	proof := func(m model) string {
		return base + "law preservation(s State, e Event) { measure(step(s, e)) == " + literal(level) + " } proof { " + m.cases() + " }\n"
	}
	healthy := affineSource(m, maps) + m.observation(c) + proof(m)
	before := time.Now()
	if out, status := checkGT(t, healthy); status != 0 {
		t.Fatalf("affine proof: %s\n%s", out, healthy)
	}
	t.Logf("certificate %d bytes, base + %d event branches, solver-free recheck %s", len(healthy), len(maps), time.Since(before))
	m.fields, m.events = []string{"p", "q", "r"}, []string{"A", "B", "C"}
	renamed := affineSource(m, maps) + m.observation(c)
	claim := proof(m)
	witness := "law changes() { measure(step(State(0, 0, 0), C)) != measure(State(0, 0, 0)) } proof { refl }\n"
	if out, status := checkGT(t, renamed+claim+witness); status != 0 {
		t.Fatalf("renamed off-level witness: %s", out)
	}

	// Changing a slope is invisible at the initial zero input. Keep the
	// original claim fixed and replay the first bad prefix independently.
	maps[1][1][1]++
	if again, _ := affineFilter(m.start, maps, bound); len(again) != 1 || !slices.Equal(again[0], c) {
		t.Fatalf("expected the same depth-one candidate, got %v", again)
	}
	mutant := affineSource(m, maps) + m.observation(c)
	if out, status := checkGT(t, mutant+claim); status != 1 || !strings.Contains(out, "law preservation: stuck normal forms differ") {
		t.Fatalf("expected failed preservation: %s", out)
	}
	first := maps[0].apply(m.start)
	bad := maps[1].apply(first)
	lost := dot(c, bad)
	if first[2] != math.MinInt64 || bad[0] != math.MinInt64 || dot(c, first) != level || lost == level {
		t.Fatalf("expected first violation after A,B: %v -> %v -> %v", m.start, first, bad)
	}
	replay := base + "law prefix() { measure(step(initial(), A)) == " + literal(level) + " } proof { refl }\n" +
		"law loss() { measure(step(step(initial(), A), B)) == " + literal(lost) + " } proof { refl }\n"
	if out, status := checkGT(t, mutant+replay); status != 0 {
		t.Fatalf("mutant replay: %s", out)
	}
	t.Logf("mutant %v -A-> %v -B-> %v: level %d -> %d", m.start, first, bad, level, lost)
}
