package temporal

import (
	"math/bits"
	"slices"
	"strconv"
	"testing"
)

// A disjunction of lower bounds: at least WF on any continuous action,
// or SF on any intermittent one. Neither set includes credited actions.
type synthClause struct {
	continuous, intermittent uint64
	witness                  *lasso
}

func synthLearn(g graph, candidates uint64, l *lasso) synthClause {
	at := 0
	step := func(event string) uint64 {
		for _, e := range g[at].Edges {
			if e.Event == event {
				at = e.To
				return e.Taken
			}
		}
		panic("synthesis: unknown oracle event " + event)
	}
	for _, event := range l.Prefix {
		step(event) // reach the loop, but don't credit the prefix
	}
	every, some, taken := candidates, uint64(0), uint64(0)
	for _, event := range l.Loop {
		every &= g[at].Enabled
		some |= g[at].Enabled
		taken |= step(event)
	}
	return synthClause{every &^ taken, some & candidates &^ (every | taken), l}
}

func synthExcluded(c synthClause, f fairness) bool {
	return c.continuous&(f.Weak|f.Strong) != 0 || c.intermittent&f.Strong != 0
}

func synthesize(g graph, candidates uint64, check oracle) solution {
	var s solution
	query := func(f fairness) *lasso {
		s.Queries++
		return check(f)
	}
	// Each fair counterexample forces at least one strict increase. Earlier
	// clauses stay satisfied, so growth takes at most two raises per action.
	var learned []synthClause
	for {
		l := query(s.Fair)
		if l == nil {
			break
		}
		c := synthLearn(g, candidates, l)
		if synthExcluded(c, s.Fair) {
			panic("synthesis: oracle returned an unfair loop")
		}
		switch {
		case c.continuous != 0:
			s.Fair.Weak |= bit(bits.TrailingZeros64(c.continuous))
		case c.intermittent != 0:
			a := bit(bits.TrailingZeros64(c.intermittent))
			s.Fair.Weak &^= a
			s.Fair.Strong |= a
		default:
			return solution{Impossible: l, Queries: s.Queries}
		}
		learned = append(learned, c)
	}

	counterexample := func(f fairness) *lasso {
		for _, c := range learned {
			if !synthExcluded(c, f) {
				return c.witness
			}
		}
		return query(f) // blocking known loops alone cannot certify sufficiency
	}
	// Try SF -> WF -> none, not just deletion. A witness to a failed
	// weakening stays fair as other components decrease. This certifies a
	// pointwise minimal solution, not the cheapest of incomparable alternatives.
	active := s.Fair.Weak | s.Fair.Strong
	if active != 0 {
		s.Weakened = make(map[int]lasso, bits.OnesCount64(active))
	}
	for ; active != 0; active &= active - 1 {
		i := bits.TrailingZeros64(active)
		a := bit(i)
		for (s.Fair.Weak|s.Fair.Strong)&a != 0 {
			trial := s.Fair
			if trial.Strong&a != 0 {
				trial.Strong &^= a
				trial.Weak |= a
			} else {
				trial.Weak &^= a
			}
			if l := counterexample(trial); l != nil {
				s.Weakened[i] = *l
				break
			}
			s.Fair = trial
		}
	}
	return s
}

// Each branch enters a disjoint ring. The only alternative to advancing
// around it is reaching Goal, so these are all bad infinite runs up to
// repetition. The prefix credits every candidate, using the loop label.
type synthRing []struct{ exit, advance uint64 }

func synthModel(t *testing.T, candidates uint64, rings []synthRing) (graph, []lasso) {
	t.Helper()
	g := graph{
		{Enabled: candidates, Edges: []edge{{"step", 1, candidates}}},
		{Trigger: true, Edges: []edge{{"finish", 2, 0}}},
		{Goal: true},
	}
	loops := make([]lasso, len(rings))
	for i, ring := range rings {
		entry, branch := len(g), strconv.Itoa(i)
		g[1].Edges = append(g[1].Edges, edge{branch, entry, 0})
		loops[i] = lasso{Prefix: []string{"step", branch}, PendingFrom: 1}
		for j, state := range ring {
			next := entry + (j+1)%len(ring)
			g = append(g, node{Enabled: state.exit | state.advance, Edges: []edge{
				{"step", next, state.advance}, {"finish", 2, state.exit},
			}})
			loops[i].Loop = append(loops[i].Loop, "step")
		}
	}
	if err := prepare(g); err != nil {
		t.Fatal(err)
	}
	return g, loops
}

// Independent of clause extraction: count opportunities per action in the
// explicit ring. Any advance taking that action discharges its obligation.
func synthRingFair(ring synthRing, f fairness) bool {
actions:
	for mask := f.Weak | f.Strong; mask != 0; mask &= mask - 1 {
		a := bit(bits.TrailingZeros64(mask))
		enabled := 0
		for _, state := range ring {
			if state.advance&a != 0 {
				continue actions
			}
			if state.exit&a != 0 {
				enabled++
			}
		}
		if enabled == len(ring) || f.Strong&a != 0 && enabled > 0 {
			return false
		}
	}
	return true
}

// Enumerate disjoint SF and WF submasks, then compare all sufficient pairs
// by dominance rather than using the synthesizer's one-step descent.
func synthBrute(candidates uint64, check oracle) (int, []fairness) {
	var sufficient, minimal []fairness
	count := 0
	for strong := candidates; ; strong = (strong - 1) & candidates {
		rest := candidates &^ strong
		for weak := rest; ; weak = (weak - 1) & rest {
			f := fairness{Weak: weak, Strong: strong}
			count++
			if check(f) == nil {
				sufficient = append(sufficient, f)
			}
			if weak == 0 {
				break
			}
		}
		if strong == 0 {
			break
		}
	}
	for _, f := range sufficient {
		if !slices.ContainsFunc(sufficient, func(other fairness) bool {
			return other != f && other.Strong&^f.Strong == 0 && other.Weak&^(f.Weak|f.Strong) == 0
		}) {
			minimal = append(minimal, f)
		}
	}
	return count, minimal
}

func TestSynthesisAgainstEnumeration(t *testing.T) {
	a, b, c := bit(0), bit(2), bit(63)
	candidates := a | b | c
	for _, tc := range []struct {
		name  string
		rings []synthRing
		want  []fairness
	}{
		{"unconditional", nil, []fairness{{}}},
		{"continuous-and-intermittent", []synthRing{
			{{exit: a, advance: b}}, {{exit: c}, {}},
		}, []fairness{{Weak: a, Strong: c}}},
		{"promote-WF-to-SF", []synthRing{
			{{exit: b}}, {{exit: b}, {}},
		}, []fairness{{Strong: b}}},
		{"incomparable", []synthRing{
			{{exit: a | c}, {exit: a}}, {{exit: b | c}, {exit: b}},
		}, []fairness{{Weak: a | b}, {Strong: c}}},
		{"downgrade-SF-but-keep-WF", []synthRing{
			{{exit: a | b}, {}}, {{exit: a}}, {{exit: b}, {}},
		}, []fairness{{Weak: a, Strong: b}}},
		{"drop-both-levels", []synthRing{
			{{exit: a | b}, {}}, {{exit: b}, {}},
		}, []fairness{{Strong: b}}},
		{"fair-at-maximum", []synthRing{
			{{exit: a}}, {{exit: bit(9), advance: a | b}, {advance: c}},
		}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, loops := synthModel(t, candidates, tc.rings)
			check := func(f fairness) *lasso {
				for i, ring := range tc.rings {
					if synthRingFair(ring, f) {
						return &loops[i]
					}
				}
				return nil
			}
			count, minima := synthBrute(candidates, check)
			if count != 27 || len(minima) != len(tc.want) {
				t.Fatalf("%d vectors, minima %+v; want 3^3 vectors, %+v", count, minima, tc.want)
			}
			for _, f := range tc.want {
				if !slices.Contains(minima, f) {
					t.Fatalf("missing %+v among minima %+v", f, minima)
				}
			}
			calls := 0
			got := synthesize(g, candidates, func(f fairness) *lasso {
				calls++
				if f.Weak&f.Strong != 0 || (f.Weak|f.Strong)&^candidates != 0 {
					t.Fatalf("invalid query %+v", f)
				}
				return check(f)
			})
			t.Logf("queries=%d exhaustive=%d minima=%d WF=%#x SF=%#x witnesses=%d impossible=%t",
				calls, count, len(minima), got.Fair.Weak, got.Fair.Strong, len(got.Weakened), got.Impossible != nil)
			if got.Queries != calls || calls > 4*bits.OnesCount64(candidates)+1 {
				t.Fatalf("reported %d queries, observed %d", got.Queries, calls)
			}
			witness := func(f fairness, l lasso) {
				t.Helper()
				for i, known := range loops {
					if l.PendingFrom == known.PendingFrom && slices.Equal(l.Prefix, known.Prefix) &&
						slices.Equal(l.Loop, known.Loop) && synthRingFair(tc.rings[i], f) {
						return
					}
				}
				t.Fatalf("not a fair counterexample to %+v: %+v", f, l)
			}
			if len(minima) == 0 {
				if got.Impossible == nil || len(got.Weakened) != 0 {
					t.Fatalf("want impossibility witness: %+v", got)
				}
				witness(fairness{Strong: candidates}, *got.Impossible)
				return
			}
			if got.Impossible != nil || !slices.Contains(minima, got.Fair) ||
				len(got.Weakened) != bits.OnesCount64(got.Fair.Weak|got.Fair.Strong) {
				t.Fatalf("want one of %+v with certificates, got %+v", minima, got)
			}
			for i, l := range got.Weakened {
				if i < 0 || i >= 64 || (got.Fair.Weak|got.Fair.Strong)&bit(i) == 0 {
					t.Fatalf("unexpected weakening for action %d", i)
				}
				witness(fairness{
					Weak:   got.Fair.Weak&^bit(i) | got.Fair.Strong&bit(i),
					Strong: got.Fair.Strong &^ bit(i),
				}, l)
			}
		})
	}
}
