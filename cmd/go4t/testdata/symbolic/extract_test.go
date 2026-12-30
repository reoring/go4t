package symbolic

import (
	"fmt"
	"math/bits"
	"strings"
	"testing"

	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

// Evaluate a batch of closed Bool queries on the original functions, without
// a second interpreter. Require a successful reduction for exactly one of
// the two possible answers. A stuck query is never interpreted as false.
func extractTruth(t *testing.T, model string, queries []string) []bool {
	t.Helper()
	var b strings.Builder
	b.WriteString(model)
	b.WriteByte('\n')
	first := strings.Count(model, "\n") + 2
	for i, q := range queries {
		fmt.Fprintf(&b, "law _no%d() { (%s) == false }\nlaw _yes%d() { (%s) == true }\n", i, q, i, q)
	}
	f, err := parser.Parse(b.String())
	if err != nil {
		t.Fatal(err)
	}
	mods, err := modules.LoadStandalone(f)
	if err != nil {
		t.Fatal(err)
	}
	p, err := types.Check(mods)
	if err != nil {
		t.Fatal(err)
	}
	failed := make([]bool, 2*len(queries))
	for _, d := range laws.CheckProgram(p) {
		i := d.Pos.Line - first
		if i < 0 || i >= len(failed) || !strings.Contains(d.Msg, ": stuck normal forms differ") {
			t.Fatal(d)
		}
		failed[i] = true
	}
	result := make([]bool, len(queries))
	for i, q := range queries {
		if failed[2*i] == failed[2*i+1] {
			t.Fatalf("no unique checked value for %s", q)
		}
		result[i] = !failed[2*i+1]
	}
	return result
}

// Pack the observations of each state expression into a cube number.
func extractLabels(t *testing.T, model string, atoms, states []string) []int {
	var b strings.Builder
	b.WriteString(model)
	for i, atom := range atoms {
		fmt.Fprintf(&b, "\nfunc _atom%d(s State) Bool { %s }\n", i, atom)
	}
	queries := make([]string, 0, len(states)*len(atoms))
	for _, s := range states {
		for i := range atoms {
			queries = append(queries, fmt.Sprintf("_atom%d(%s)", i, s))
		}
	}
	labels := make([]int, len(states))
	for i, yes := range extractTruth(t, b.String(), queries) {
		if yes {
			labels[i/len(atoms)] |= 1 << (i % len(atoms))
		}
	}
	return labels
}

// For region search only, union the successors over all events. No claim
// about these search edges follows from checking the resulting invariant.
type extractGraph []uint32

func (g extractGraph) closure(seen uint32) uint32 {
	for todo := seen; todo != 0; {
		next := g[bits.TrailingZeros32(todo)] &^ seen
		todo = (todo & (todo - 1)) | next
		seen |= next
	}
	return seen
}

// Pull back a union of safe cubes. Instead of repeating all coordinates in
// every disjunct, forbid cubes in the complement. Drop a coordinate whenever
// the enlarged exclusion still misses every admitted valuation.
func extractCNF(t *testing.T, name string, atoms []string, domain, reached, admitted uint32) string {
	t.Helper()
	if reached == 0 || reached&^admitted != 0 || admitted&^domain != 0 {
		t.Fatalf("%s invalid region: reached=%b admitted=%b safe=%b", name, reached, admitted, domain)
	}
	clauses := []string{"safe(s)"}
	literals := 1
	for missing := domain &^ admitted; missing != 0; {
		row := bits.TrailingZeros32(missing)
		cube := func(mask int) uint32 {
			var set uint32
			for i := range 1 << len(atoms) {
				if (i^row)&mask == 0 {
					set |= 1 << i
				}
			}
			return set
		}
		mask := 1<<len(atoms) - 1
		var terms []string
		for i, atom := range atoms {
			trial := mask &^ (1 << i)
			if cube(trial)&admitted == 0 {
				mask = trial
				continue
			}
			if row&(1<<i) != 0 {
				atom = "!" + atom
			}
			terms = append(terms, atom)
		}
		missing &^= cube(mask)
		literals += len(terms)
		clauses = append(clauses, "("+strings.Join(terms, " || ")+")")
	}
	region := strings.Join(clauses, " && ")
	n := bits.OnesCount32(reached)
	t.Logf("%s closure=%b (%d safe cubes), generalized=%b; raw DNF %d literals -> CNF %d clauses/%d literals: %s",
		name, reached, n, admitted, n*(len(atoms)+1), len(clauses), literals, region)
	return region
}

// Delivery hides visibility behind safety. Reservation hides the absolute
// generation and the absorbing sent bit. Keep Bad separate in every view.
func extractFromSteps(t *testing.T, name, model string, atoms, states, events []string) string {
	terms := []string{"initial()"}
	for _, s := range states {
		terms = append(terms, s)
		for _, e := range events {
			terms = append(terms, "step("+s+", "+e+")")
		}
	}
	labels := extractLabels(t, model, append(atoms, "!safe(s)"), terms)
	bad := 1 << len(atoms)
	g := make(extractGraph, bad+1)
	for i := 1; i < len(labels); i += len(events) + 1 {
		from := min(labels[i], bad)
		for _, dst := range labels[i+1 : i+1+len(events)] {
			g[from] |= 1 << min(dst, bad)
		}
	}
	reached := g.closure(1 << min(labels[0], bad))
	// Generalize the forward image by admitting additional cubes together
	// with their entire closure, but never if that introduces Bad.
	admitted := reached
	for i := range bad {
		if g[i] == 0 {
			t.Fatalf("%s: no transitions for safe cube %d", name, i)
		}
		if admitted&(1<<i) == 0 {
			if extra := g.closure(1 << i); extra&(1<<bad) == 0 {
				admitted |= extra
			}
		}
	}
	t.Logf("%s search: %d projected step observations, %d blocks including Bad", name, len(states)*len(events), len(g))
	return extractCNF(t, name, atoms, 1<<bad-1, reached, admitted)
}

// The only replay artifact: three ordinary laws over the original State,
// Event and detail functions. No may predicate, solver or search premise.
func extractLaws(region, initial, step, tactic string) string {
	return fmt.Sprintf(`
func discovered(s State) Bool {
  %s
}

law base() { discovered(%s) } proof { refl }

law preservation(s State, e Event) requires discovered(s) {
  discovered(%s)
} proof {
  %s
}

law consequence(s State) requires discovered(s) { safe(s) } proof { refl }
`, region, initial, step, tactic)
}

func extractCheck(t *testing.T, model, declarations, mutant string) {
	t.Helper()
	if out, code := checkGT(t, model+declarations); code != 0 || out != "" {
		t.Fatalf("region replay failed: %s\n%s", out, declarations)
	}
	out, code := checkGT(t, mutant)
	if code != 1 || strings.Count(out, ": law ") != 1 || !strings.Contains(out, "law preservation: stuck normal forms differ") ||
		!strings.Contains(out, "LHS: false\nRHS: true") {
		t.Fatalf("expected only a false preservation branch, got %d: %s", code, out)
	}
	t.Logf("Route B: base, preservation, consequence accepted (%d declaration bytes); mutant preservation rejected:\n%s", len(declarations), out)
}

func TestExtractDelivery(t *testing.T) {
	model := source(t, deliveryFile)
	var states []string
	for i := range 16 {
		states = append(states, fmt.Sprintf("State(%t, %t, %t, %t)", i&1 != 0, i&2 != 0, i&4 != 0, i&8 != 0))
	}
	region := extractFromSteps(t, "delivery", model, []string{"s.closed", "s.pending", "s.invalidated"}, states, []string{"Send", "Fence", "Arrive", "Reopen"})
	decls := extractLaws(region, "initial()", "step(s, e)", `match s {
    State(c, p, i, v) => match c {
      true => match v {
        true => absurd
        false => match p { true | false => match e }
      }
      false => match p { true | false => match e }
    }
  }`)
	// Compare the actual emitted expression, not its spelling or the graph,
	// to the independently selected v0.7 strengthening over all 16 states.
	for i, pair := range extractLabels(t, model+decls, []string{"discovered(s)", "safe(s) && (!s.closed || !s.pending || s.invalidated)"}, states) {
		if pair == 1 || pair == 2 {
			t.Fatalf("v0.7 disagreement on %s", states[i])
		}
	}
	t.Log("delivery: equivalent to safe and (closed && pending => invalidated) on all 16 valuations")
	mutant := strings.Replace(model, "invalidated: s.pending", "invalidated: false", 1)
	extractCheck(t, model, decls, mutant+decls)
}

func extractReservation(t *testing.T, equality string) string {
	t.Helper()
	model := source(t, "reservation/model.gt")
	// For these controls the differences request-current tested before and
	// after one step are 0, 1 and 2. Include an outside class as well. These
	// representatives propose a region; replay quantifies over both Ints.
	var states []string
	for delta := range 4 {
		for i := range 8 {
			states = append(states, fmt.Sprintf("State(0, %d, %t, %t, %t)", delta, i&1 != 0, i&2 != 0, i&4 != 0))
		}
	}
	region := extractFromSteps(t, "reservation", model, []string{"s.pending", "s.revoked", "(" + equality + ")"}, states, []string{"Issue", "Advance", "Revoke", "Deliver"})
	decls := extractLaws(region, "initial()", "step(s, e)", `match s {
    State(current, request, pending, revoked, sent) => match sent {
      true => refl
      false => match pending {
        false => match e
        true => match revoked { true | false => match e }
      }
    }
  }`)
	t.Logf("reservation: %d declaration bytes", len(decls))
	return decls
}
