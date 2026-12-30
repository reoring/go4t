package symbolic

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

// The certificates below are inputs, not templates used by the binder.
// Share the case split only: the two routes have different obligations.
const evidenceSplit = `match s.sent {
  true => match safe(s)
  false => match s.pending {
    true | false => match s.revoked {
      true | false => match s.current == s.request {
        true | false => match e {
          Issue | Revoke => refl
          Advance => match s.current + 1 == s.request
          Deliver => refl
        }
      }
    }
  }
}`

const evidenceA = `
func evEdge(a Block, e Event, b Block) Bool {
  if a == Delivered || a == Bad { a == b } else {
    match e {
      Issue => b == Fresh
      Revoke => b == Clear
      Advance => if a == Stale { b == Fresh || b == Stale } else if a == Fresh { b == Stale || b == Fresh } else { b == a }
      Deliver => if a == Fresh { b == Delivered } else { b == Clear }
    }
  }
}
law evStart() { project(initial(0), true) == Clear } proof { refl }
law evCover(s State, e Event) {
  evEdge(project(s, true), e, project(step(s, e, false), true))
} proof { ` + evidenceSplit + ` }
law evReflect(s State) { safe(s) || (project(s, true) == Bad) } proof { match safe(s) }
`

const evidenceB = `
func evInv(s State) Bool { safe(s) }
law evBase() { evInv(initial(0)) } proof { refl }
law evPreserve(s State, e Event) { !evInv(s) || evInv(step(s, e, false)) } proof { ` + evidenceSplit + ` }
law evGoal(s State) requires evInv(s) { safe(s) } proof { refl }
`

const evidenceHistory = `
func evInv(s State) Bool { safe(s) && s.phase != Stale }
law evBase() { evInv(initial()) } proof { refl }
law evPreserve(s State, e Event) { !evInv(s) || evInv(step(s, e, false)) } proof {
  match s.phase { Idle | Queued | Stale | Leaked => match e }
}
law evGoal(s State) requires evInv(s) { safe(s) } proof { refl }
`

func TestEvidenceBinding(t *testing.T) {
	generation, history := source(t, generationFile), source(t, historyFile)
	const c, f, s, d, bad = 1 << clearBlock, 1 << freshBlock, 1 << staleBlock, 1 << deliveredBlock, 1 << badBlock
	a := evidence{model: generation, proof: evidenceA, table: relation{
		{f, c, c, c}, {f, c, s | f, d}, {f, c, s | f, c}, {d, d, d, d}, {bad, bad, bad, bad},
	}}
	b := evidence{model: generation, proof: evidenceB}
	h := evidence{model: history, proof: evidenceHistory}
	search := func(ev evidence) evidence {
		reached, _, _ := ev.table.closure()
		ev.reached = 0
		for _, a := range reached {
			ev.reached |= 1 << a
		}
		return ev
	}
	a = search(a)
	mutate := func(ev evidence, before, after string) evidence {
		if strings.Count(ev.proof, before) != 1 {
			t.Fatalf("mutation must have one site: %q", before)
		}
		ev.proof = strings.Replace(ev.proof, before, after, 1)
		return ev
	}
	accepted, denied := 0, 0
	check := func(name, file, claim string, ev evidence, want string) {
		t.Helper()
		got := evidenceCheck(t, file, claim, ev)
		if got != want {
			t.Fatalf("%s: %s, want %s", name, got, want)
		}
		if got == "accepted" {
			accepted++
		} else {
			denied++
		}
		t.Logf("%s: %s", name, got)
	}
	may := func(name string, ev evidence, want string) { check("A/"+name, generationFile, "may", ev, want) }
	check("B/strengthened", historyFile, "no stale", h, "accepted")

	// Change both copies consistently: mere agreement cannot catch these.
	missing := mutate(a, "b == Delivered", "b == Clear")
	missing.table[freshBlock][3] = c
	may("removed delivery", search(missing), "law/evCover")
	one := mutate(a, "b == Fresh || b == Stale", "b == Stale")
	one.table[staleBlock][2] = s
	may("removed one real Advance successor", search(one), "law/evCover")
	check("B/still valid without either table", generationFile, "safe", b, "accepted")
	falseInv := mutate(b, "Bool { safe(s) }", "Bool { safe(s) && !s.sent }")
	check("B/false direct invariant", generationFile, "never sent", falseInv, "law/evPreserve")
	may("still valid without direct invariant", a, "accepted")

	// Same closure but different transition table. Also check the converse:
	// an extra edge is sound containment, but reaching Bad is not safety.
	one.proof = a.proof
	may("substituted search table", search(one), "law/evRowStaleAdvance")
	unreachable := a
	unreachable.table[badBlock][0] = c
	may("substitution in unreachable row", unreachable, "law/evRowBadIssue")
	loose := mutate(a, "Revoke => b == Clear", "Revoke => b == Clear || b == Bad")
	for _, from := range []block{clearBlock, freshBlock, staleBlock} {
		loose.table[from][1] |= bad
	}
	may("unsafe closure", search(loose), "closure/Bad")
	forged := a
	forged.reached &^= d
	may("forged reached set", forged, "closure/reached")
	may("changed start", mutate(a, "initial(0)", "initial(1)"), "binding/start")
	may("weakened safety", mutate(a, "safe(s) ||", "!s.sent || s.sent ||"), "binding/reflection")
	may("projection swapped", mutate(a, "project(s, true), e", "project(s, false), e"), "binding/coverage")
	may("missing event", mutate(a, "Deliver => refl", ""), "typing/non-exhaustive match; missing: Deliver")
	may("sample", mutate(a, "proof { refl }", "proof { sample(1) }"), "binding/start")
	wrong := a
	wrong.model = strings.Replace(generation, "s.current + 1", "s.current + 2", 1)
	may("wrong model bytes", wrong, "binding/source")
	check("B/wrong transition", generationFile, "safe", mutate(b, "step(s, e, false)", "step(s, e, true)"), "binding/preservation")
	check("B/extra premise", historyFile, "no stale", mutate(h, "requires evInv(s)", "requires evInv(s) requires s.history == 0"), "binding/consequence")
	weak := mutate(h, " && s.phase != Stale", "")
	check("B/removed selected conjunct", historyFile, "no stale", weak, "binding/region")
	check("B/actually selecting safe alone", historyFile, "safe", weak, "law/evPreserve")
	other := mutate(h, "{ safe(s) } proof", "{ s.history == s.history } proof")
	if out, code := checkGT(t, other.model+other.proof); code != 0 {
		t.Fatalf("unrelated theorem must pass the ordinary checker: %s", out)
	}
	check("B/unrelated theorem (check exit 0)", historyFile, "no stale", other, "binding/consequence")
	t.Logf("certificate controls: accepted=%d denied=%d", accepted, denied)
}

func TestEvidenceWrap(t *testing.T) {
	// The compressed history laws in this same source justify waiting(g,n)
	// with unsigned repetition counts. Its next Advance wraps Max to Min.
	const witness = `
law evBeforeWrap() {
  (waiting(-9223372036854775808,-1).current, project(waiting(-9223372036854775808,-1),true)) == (9223372036854775807,Stale)
}
law evAfterWrap() {
  (step(waiting(-9223372036854775808,-1),Advance,false).current, project(step(waiting(-9223372036854775808,-1),Advance,false),true)) == (%d,%s)
}
`
	model := source(t, generationFile)
	for _, tc := range []struct {
		current int64
		block   string
		code    int
	}{{math.MinInt64, "Fresh", 0}, {math.MaxInt64, "Stale", 1}} {
		out, code := checkGT(t, model+fmt.Sprintf(witness, tc.current, tc.block))
		if code != tc.code || code != 0 && !strings.Contains(out, "law evAfterWrap: stuck normal forms differ") {
			t.Fatalf("Advance expected %d/%s: check exit %d: %s", tc.current, tc.block, code, out)
		}
		t.Logf("Stale/Advance -> %d/%s: evAfterWrap exit=%d (saturating arithmetic must fail)", tc.current, tc.block, code)
	}
}

// Check the claimed abstract arcs separately from replay. A ground tuple
// for every prefix binds its actual projection AND original safety value.
// Prefix zero is the actual initial state, never a caller-supplied state.
func evidenceReplay(t *testing.T, faulty, refined bool, events, path []string) string {
	t.Helper()
	if len(path) != len(events)+1 || path[len(events)] != "Bad" {
		return "trace/shape"
	}
	view := fmt.Sprintf("View(%t,%t)", refined, refined)
	state := "initial()"
	var b strings.Builder
	b.WriteString(source(t, historyFile))
	for i, to := range path {
		if !slices.Contains([]string{"Clear", "Pending", "Expired", "Bad"}, to) {
			return "trace/block"
		}
		if i > 0 {
			e := events[i-1]
			if !slices.Contains([]string{"Issue", "Revoke", "Deliver", "Zero", "One"}, e) {
				return "trace/event"
			}
			fmt.Fprintf(&b, "\nlaw evArc%d() { may(%s,%s,%s,%s,%t) }", i, path[i-1], e, to, view, faulty)
			state = fmt.Sprintf("step(%s,%s,%t)", state, e, faulty)
		}
		fmt.Fprintf(&b, "\nlaw evPrefix%d() { (project(%s,%s),safe(%s)) == (%s,%t) }\n", i, state, view, state, to, i < len(events))
	}
	out, code := checkGT(t, b.String())
	if code == 0 {
		return "accepted"
	}
	for i := range path {
		if strings.Contains(out, fmt.Sprintf("law evArc%d: stuck normal forms differ", i)) {
			return fmt.Sprintf("trace/arc %d", i)
		}
		if strings.Contains(out, fmt.Sprintf("law evPrefix%d: stuck normal forms differ", i)) {
			return fmt.Sprintf("trace/prefix %d", i)
		}
	}
	t.Fatalf("unexpected replay failure: %s", out)
	return ""
}

func TestEvidenceConcreteClaim(t *testing.T) {
	word := []string{"Issue", "Revoke", "Deliver"}
	path := []string{"Clear", "Pending", "Expired", "Bad"}
	for _, tc := range []struct {
		name            string
		faulty, refined bool
		events, path    []string
		want            string
	}{
		{"real", true, true, word, path, "accepted"},
		{"spurious reported true", false, false, []string{"Deliver"}, []string{"Clear", "Bad"}, "trace/prefix 1"},
		{"after first unsafe prefix", true, true, append(word, "One"), append(path, "Bad"), "trace/prefix 3"},
		{"not an input", true, true, []string{"Leak"}, []string{"Clear", "Bad"}, "trace/event"},
	} {
		got := evidenceReplay(t, tc.faulty, tc.refined, tc.events, tc.path)
		if got != tc.want {
			t.Fatalf("%s: %s, want %s", tc.name, got, tc.want)
		}
		t.Logf("concrete claim %s events=%v: %s", tc.name, tc.events, got)
	}
}
