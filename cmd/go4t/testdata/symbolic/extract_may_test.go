package symbolic

import (
	"fmt"
	"math/bits"
	"strings"
	"testing"
)

// Independent controls for Route B. Close the old fixture's refined May,
// starting at the projection of the actual initial state. The parent also
// supplies regions from independently discovered generation tables.
func extractMay(t *testing.T, model, initial, view string, blocks, events []string) uint32 {
	var queries []string
	for _, b := range blocks {
		queries = append(queries, fmt.Sprintf("project(%s, %s) == %s", initial, view, b))
	}
	for _, a := range blocks {
		for _, b := range blocks {
			var terms []string
			for _, e := range events {
				terms = append(terms, fmt.Sprintf("may(%s, %s, %s, %s, false)", a, e, b, view))
			}
			queries = append(queries, strings.Join(terms, " || "))
		}
	}
	g := make(extractGraph, len(blocks))
	var start uint32
	for i, yes := range extractTruth(t, model, queries) {
		if !yes {
			continue
		}
		if i < len(g) {
			start |= 1 << i
		} else {
			g[i/len(g)-1] |= 1 << (i % len(g))
		}
	}
	if bits.OnesCount32(start) != 1 {
		t.Fatalf("expected one projected initial block, got %b", start)
	}
	return g.closure(start)
}

// Build the raw block disjunction before simplifying. State expressions
// enumerate only the finite controls observed by project, not Int histories.
func extractPullback(t *testing.T, name, model, view string, reached, atoms, states []string) string {
	t.Helper()
	var terms []string
	for _, b := range reached {
		terms = append(terms, "(project(s, "+view+") == "+b+")")
	}
	raw := strings.Join(terms, " || ")
	t.Logf("%s: %d reached blocks -> %s", name, len(reached), raw)
	labels := extractLabels(t, model, append(atoms, "safe(s)", raw), states)
	var domain, included uint32
	safe := 1 << len(atoms)
	for _, row := range labels {
		bit := uint32(1) << (row & (safe - 1))
		if row&safe != 0 {
			domain |= bit
		}
		if row&(safe<<1) != 0 {
			if row&safe == 0 {
				t.Fatal("unsafe control in reached blocks")
			}
			included |= bit
		}
	}
	return extractCNF(t, name, atoms, domain, included, included)
}

// Drop the old abstraction and all its laws from the replay subject. The
// retained initial, step and safe are the original declarations, unedited.
func extractDetail(t *testing.T, model, boundary string) string {
	t.Helper()
	prefix, _, ok := strings.Cut(model, boundary)
	if !ok {
		t.Fatalf("missing detail boundary %q", boundary)
	}
	return prefix
}

func checkRegion(t *testing.T, reached []block) {
	t.Helper()
	model := source(t, generationFile)
	var blocks, states []string
	for _, b := range reached {
		blocks = append(blocks, blockNames[b])
	}
	for i := range 16 {
		states = append(states, fmt.Sprintf("State(0, %d, %t, %t, %t)", i&1, i&2 != 0, i&4 != 0, i&8 != 0))
	}
	region := extractPullback(t, "generation", model, "true", blocks, []string{"s.pending", "s.revoked", "s.sent", "(s.current == s.request)"}, states)
	decls := extractLaws(region, "initial(0)", "step(s, e, false)", `match s {
    State(current, request, pending, revoked, sent) => match sent {
      true => refl
      false => match pending {
        false => match e
        true => match revoked {
          true => match e
          false => match current == request { true | false => match e }
        }
      }
    }
  }`)
	detail := extractDetail(t, model, "func waiting(")
	extractCheck(t, detail, decls, detail+strings.Replace(decls, "step(s, e, false)", "step(s, e, true)", 1))
}

func TestExtractGeneration(t *testing.T) {
	mask := extractMay(t, source(t, generationFile), "initial(0)", "true", blockNames[:], eventNames[:])
	var reached []block
	for b := range blockCount {
		if mask&(1<<b) != 0 {
			reached = append(reached, b)
		}
	}
	checkRegion(t, reached)
}

func TestExtractHistory(t *testing.T) {
	model := source(t, historyFile)
	blocks := []string{"Clear", "Pending", "Expired", "Bad"}
	const view = "View(true, true)"
	mask := extractMay(t, model, "initial()", view, blocks, []string{"Issue", "Revoke", "Deliver", "Zero", "One"})
	var reached, states []string
	for i, b := range blocks {
		if mask&(1<<i) != 0 {
			reached = append(reached, b)
		}
	}
	for _, p := range []string{"Idle", "Queued", "Stale", "Leaked"} {
		states = append(states, "State("+p+", 0)")
	}
	region := extractPullback(t, "history", model, view, reached, []string{"(s.phase == Queued)", "(s.phase == Stale)"}, states)
	decls := extractLaws(region, "initial()", "step(s, e, false)", `match s {
    State(phase, history) => match phase {
      Idle | Queued | Stale | Leaked => match e
    }
  }`)
	detail := extractDetail(t, model, "type View =")
	extractCheck(t, detail, decls, detail+strings.Replace(decls, "step(s, e, false)", "step(s, e, true)", 1))
}
