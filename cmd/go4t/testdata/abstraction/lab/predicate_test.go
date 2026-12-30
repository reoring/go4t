package lab

import (
	"math/bits"
	"slices"
	"testing"

	m "go4trun/refinement"
)

// Only the tiny Release experiment packs one truth value per concrete row.
// Raw fields enter here, after construction of the quotient and test DAG.
type predicateFormula struct {
	text string
	yes  uint64
}

// Try literals first, then binary operations on literals. Retain one spelling
// per Ready truth table, but evaluate each expression on the entire domain.
func predicateVocabulary(armed uint64, fields ...predicateFormula) []predicateFormula {
	var literals, forms []predicateFormula
	seen := map[uint64]bool{}
	add := func(f predicateFormula) {
		if key := f.yes & armed; !seen[key] {
			seen[key] = true
			forms = append(forms, f)
		}
	}
	for _, f := range fields {
		literals = append(literals, f, predicateFormula{"!" + f.text, ^f.yes})
	}
	for _, x := range literals {
		add(x)
	}
	for i, x := range literals {
		for _, y := range literals[i+1:] {
			add(predicateFormula{x.text + " && " + y.text, x.yes & y.yes})
			add(predicateFormula{x.text + " || " + y.text, x.yes | y.yes})
			add(predicateFormula{x.text + " == " + y.text, ^(x.yes ^ y.yes)})
		}
	}
	return forms
}

func predicateFit(forms []predicateFormula, armed, target uint64) (predicateFormula, bool) {
	for _, f := range forms {
		if f.yes&armed == target {
			return f, true
		}
	}
	return predicateFormula{}, false
}

// Every column must be constant on every fiber and the resulting vectors
// must be injective. Check both conditions again after changing the roots.
func predicateExact(classes []uint64, roots []predicateFormula) bool {
	seen := make(map[uint64]bool, len(classes))
	for _, class := range classes {
		if class == 0 {
			return false
		}
		var vector uint64
		for j, root := range roots {
			if matches := class & root.yes; matches != 0 {
				if matches != class {
					return false
				}
				vector |= 1 << j
			}
		}
		if seen[vector] {
			return false
		}
		seen[vector] = true
	}
	return true
}

// Delete redundant vector coordinates, NOT nodes of the proof DAG: a root
// we stop displaying may still be a suffix of a necessary test.
func predicateReduce(t *testing.T, classes []uint64, roots, forms []predicateFormula, armed uint64, repairs int) {
	if !predicateExact(classes, roots) {
		t.Fatal("concrete predicate vectors do not reproduce the quotient")
	}
	n := len(roots)
	for i := n - 1; i >= 0; i-- {
		old := roots[i]
		roots[i].yes = 0
		if predicateExact(classes, roots) {
			roots = slices.Delete(roots, i, i+1)
		} else {
			roots[i] = old
		}
	}
	if !predicateExact(classes, roots) || repairs == 2 && len(roots) == n {
		t.Fatal("failed to remove redundant roots while preserving all classes")
	}
	for i, old := range roots {
		if old.yes&armed == 0 || old.yes&armed == armed {
			continue
		}
		for _, f := range forms {
			// With two Ready classes only a polarity change is possible.
			yes := f.yes & armed
			if yes == old.yes || repairs > 0 && yes == armed&^old.yes {
				continue
			}
			roots[i] = predicateFormula{f.text, yes}
			if predicateExact(classes, roots) {
				t.Logf("B repairs=%d basis=%d reduced=%d; alternative on Ready: replace (%s) with (%s), same vectors' partition on all rows", repairs, n, len(roots), old.text, f.text)
				return
			}
		}
		roots[i] = old
	}
	t.Fatal("no alternative Ready predicate set")
}

// Follow the actual DAG, then replay its word on emitted states. Orient the
// explanation by the observed RejectPatch mark, regardless of which of the
// two outcomes was selected as the separating equality.
func predicateReplay(t *testing.T, s Source, states []m.Detail, tests []Predicate, k int, column []bool) ([]string, []string, uint64) {
	var prefix []int
	var word []string
	for tests[k].Kind == Pre {
		e := tests[k].Event
		prefix = append(prefix, e)
		word = append(word, s.Events[e])
		k = tests[k].Child
	}
	leaf := tests[k]
	if leaf.Kind != OutputIs || s.Events[leaf.Event] != m.CommandPatch.String() {
		t.Fatalf("unexpected distinction on Ready: %v then %+v", word, leaf)
	}
	word = append(word, s.Events[leaf.Event])
	outputs := make([]string, len(states))
	var reject uint64
	for i, d := range states {
		at := i
		for _, event := range prefix {
			edge := s.Step(at, event)
			if edge.To < 0 || edge.Taken || edge.Output != marks(m.Trace{}) || s.Label(at) != s.Label(edge.To) {
				t.Fatalf("non-silent repair in %v from %+v", word, d)
			}
			at = edge.To
		}
		trace := m.DetailStep(states[at], m.CommandPatch, m.FaultCorrect).F1
		outputs[i] = marks(trace)
		if column[i] != (outputs[i] == leaf.Output && !leaf.Taken) {
			t.Fatalf("DAG and replay disagree for %v from %+v", word, d)
		}
		if slices.Contains(trace.Marks, m.MarkRejectPatch) {
			reject |= 1 << i
		} else if d.Armed && !slices.Contains(trace.Marks, m.MarkCommitPatch) {
			t.Fatalf("no Patch decision for %v from %+v", word, d)
		}
	}
	return word, outputs, reject
}

// Compare old fibers by concrete value, not discovery order. The hand
// projection is consulted only after finding a distinguishing sequence.
func predicateWitness(t *testing.T, states []m.Detail, previous map[m.Detail]int, word, outputs []string, added string) bool {
	first := make(map[int]int)
	for i, d := range states {
		if !d.Armed {
			continue
		}
		class, known := previous[d]
		if previous != nil && !known {
			t.Fatalf("new Ready state outside previous domain: %+v", d)
		}
		j, found := first[class]
		if !found {
			first[class] = i
			continue
		}
		if outputs[j] == outputs[i] {
			continue
		}
		other := states[j]
		if previous != nil && (len(word) != 2 || word[0] != added || m.Project(other, m.FaultCorrect) != m.Project(d, m.FaultCorrect)) {
			t.Fatalf("unexpected previous-projection witness: %v", word)
		}
		t.Logf("B previous projection rejected=%t witness %v: (uid=%t rv=%t) %s vs (uid=%t rv=%t) %s", previous != nil, word, other.UidMatches, other.VersionMatches, outputs[j], d.UidMatches, d.VersionMatches, outputs[i])
		return true
	}
	return false
}

func experimentB(t *testing.T, minimize Minimize) {
	var previous map[m.Detail]int
	for repairs := range 3 {
		s, states := release(repairs)
		g := s.Graph()
		p := minimize(g)
		tests := basis(p.Q)
		if len(states) > 64 || len(tests) >= len(p.Q.Labels) {
			t.Fatalf("Release row or basis bound exceeded: rows=%d quotient=%d tests=%d", len(states), len(p.Q.Labels), len(tests))
		}
		classes := make([]uint64, len(p.Q.Labels))
		current := make(map[m.Detail]int, len(states))
		uid, rv := predicateFormula{text: "uidMatches"}, predicateFormula{text: "versionMatches"}
		var armed uint64
		for i, d := range states {
			bit := uint64(1) << i
			classes[p.Class[i]] |= bit
			current[d] = p.Class[i]
			if d.UidMatches {
				uid.yes |= bit
			}
			if d.VersionMatches {
				rv.yes |= bit
			}
			if d.Armed {
				armed |= bit
				t.Logf("B repairs=%d Ready uid=%t rv=%t class=%d", repairs, d.UidMatches, d.VersionMatches, p.Class[i])
			}
		}
		ready := 0
		for _, c := range classes {
			if c&armed != 0 {
				ready++
			}
		}
		forms := predicateVocabulary(armed, uid, rv)
		limited := predicateVocabulary(armed, uid)
		if bits.OnesCount64(armed) != 4 || ready != 2+repairs || len(forms) != 16 || len(limited) != 4 {
			t.Fatalf("repairs=%d Ready rows=%d classes=%d truth tables=%d/%d", repairs, bits.OnesCount64(armed), ready, len(forms), len(limited))
		}

		roots := make([]predicateFormula, len(tests))
		columns := make([][]bool, len(tests))
		var witnessed, patch bool
		for k, test := range tests {
			col := make([]bool, len(states))
			predicateColumn(g, test, columns[:k], col)
			columns[k] = col
			var yes uint64
			for i, match := range col {
				if match {
					yes |= 1 << i
				}
			}
			roots[k].yes = yes
			if yes&armed == 0 || yes&armed == armed {
				continue
			}
			word, outputs, reject := predicateReplay(t, s, states, tests, k, col)
			f, ok := predicateFit(forms, armed, reject)
			root, exact := predicateFit(forms, armed, yes)
			if !ok || !exact {
				t.Fatalf("no guarded expression for %v on all %d rows", word, len(states))
			}
			roots[k].text = root.text
			unguarded := bits.OnesCount64((f.yes ^ reject) & ((uint64(1) << len(states)) - 1))
			t.Logf("B repairs=%d Ready classes=%d p%d=%s on Ready; %v rejects iff armed && (%s), checked=%d unguarded errors=%d", repairs, ready, k, root.text, word, f.text, len(states), unguarded)
			if len(word) == 1 {
				patch = true
				if _, found := predicateFit(limited, armed, reject); found || unguarded == 0 {
					t.Fatal("expected UID-only vocabulary and unguarded simplification to fail for Patch")
				}
				t.Logf("B Patch rejection not expressible by any of %d UID-only truth tables", len(limited))
			}
			if !witnessed {
				witnessed = predicateWitness(t, states, previous, word, outputs, s.Events[len(s.Events)-1])
			}
		}
		if !witnessed || !patch {
			t.Fatalf("missing distinguishing sequence or Patch predicate with %d repairs", repairs)
		}
		predicateReduce(t, classes, roots, forms, armed, repairs)
		previous = current
	}
}
