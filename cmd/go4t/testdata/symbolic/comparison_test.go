package symbolic

import (
	"context"
	"encoding/json"
	"fmt"
	"math/bits"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/internal/driver"
)

// Compile the original step, safety and hand-written May separately from
// every candidate. A witness on one representative can refute containment;
// successful samples never authorize an exclusion.
func compiledGeneration(t *testing.T) *driver.Module {
	t.Helper()
	mod, err := driver.PrepareBuildModule("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mod.Close)
	if out, err := exec.Command(cli, "build", "--emit-go", filepath.Join(mod.Dir, "model"), "--package", "model", generationFile).CombinedOutput(); err != nil {
		t.Fatalf("compile generation control: %v\n%s", err, out)
	}
	if err := mod.Build(context.Background(), generationProbe); err != nil {
		t.Fatal(err)
	}
	return mod
}

type probeResult struct {
	Sampled, Hand relation
	Checked       int
	FirstFailure  int
	Sent          bool
}

func probe(t *testing.T, mod *driver.Module, faulty bool, word []string) probeResult {
	t.Helper()
	in, err := json.Marshal(struct {
		Faulty bool
		Word   []string
	}{faulty, word})
	if err != nil {
		t.Fatal(err)
	}
	var got probeResult
	if err := mod.RunJSON(context.Background(), 5*time.Second, in, &got); err != nil {
		t.Fatal(err)
	}
	if got.Checked == 0 {
		t.Fatal("no detail transitions exercised")
	}
	return got
}

func relationSize(r relation) int {
	n := 0
	for _, row := range r {
		for _, mask := range row {
			n += bits.OnesCount8(mask)
		}
	}
	return n
}

func requireSubset(t *testing.T, sub, sup relation) {
	t.Helper()
	for from, row := range sub {
		for e, mask := range row {
			if missing := mask &^ sup[from][e]; missing != 0 {
				t.Fatalf("missing %s/%s -> %s", blockNames[from], eventNames[e], blockNames[bits.TrailingZeros8(missing)])
			}
		}
	}
}

func TestGenerationComparison(t *testing.T) {
	mod := compiledGeneration(t)
	for _, faulty := range []bool{false, true} {
		control := probe(t, mod, faulty, []string{"Issue", "Deliver"})
		if !control.Sent || control.FirstFailure != -1 {
			t.Fatal("valid delivery did not succeed")
		}
		if stale := probe(t, mod, faulty, []string{"Issue", "Revoke", "Deliver"}); stale.Sent || stale.FirstFailure != -1 {
			t.Fatal("revocation ignored")
		}
		if m := probe(t, mod, false, []string{"Issue", "Advance", "Deliver"}); m.Sent || m.FirstFailure != -1 {
			t.Fatal("healthy control accepted stale delivery")
		}
		// Only the explicit SMT comparison requires a solver. Validation of
		// these tables below uses the unmodified go4t checker, not Z3.
		exact := solverMay(t, faulty, false)
		hybrid := solverMay(t, faulty, true)
		if hybrid != exact {
			t.Fatalf("SMT/hybrid disagreement: %v vs %v", exact, hybrid)
		}
		requireSubset(t, control.Sampled, exact)
		requireSubset(t, exact, control.Sampled) // samples witness every solver-positive cell in this fixture
		requireSubset(t, exact, control.Hand)
		t.Logf("faulty=%t: %d emitted transitions, %d distinct triples, hand May=%d", faulty, control.Checked, relationSize(exact), relationSize(control.Hand))
		envelope := proofMay(t, faulty)
		requireSubset(t, exact, envelope)
		if !envelope.has(freshBlock, 2, freshBlock) || exact.has(freshBlock, 2, freshBlock) || relationSize(envelope) != relationSize(exact)+1 {
			t.Fatalf("unexpected difference between proof and existential relations: %v vs %v", envelope, exact)
		}
		// A sound envelope is a separate object, not a certificate for the
		// tighter relation. Compare both closures and re-prove the actual
		// symbolic region for each distinct table, including the SMT one.
		verified := make(map[relation]bool)
		abstractReached, _, abstractWord := envelope.closure()
		for _, trial := range []struct {
			name string
			r    relation
		}{
			{"native", nativeMay(t, faulty)}, {"proof", envelope}, {"SMT", exact}, {"hybrid", hybrid},
		} {
			t.Run(fmt.Sprintf("%s/faulty=%t", trial.name, faulty), func(t *testing.T) {
				r := trial.r
				requireSubset(t, exact, r)
				seen, edges, word := r.closure()
				if !slices.Equal(seen, abstractReached) || !slices.Equal(word, abstractWord) {
					t.Fatalf("precision difference changed reached region or first candidate: %v %v", seen, word)
				}
				if !verified[r] {
					checkSimulation(t, r, faulty, r == exact)
					if !faulty {
						checkRegion(t, seen)
					}
					verified[r] = true
				}
				t.Logf("all triples=%d extra=%d reached=%d reachable edges=%d violation=%v", relationSize(r), relationSize(r)-relationSize(exact), len(seen), edges, word)
				if faulty {
					if !slices.Equal(word, []string{"Issue", "Advance", "Deliver"}) {
						t.Fatalf("wrong mutant trace: %v", word)
					}
					got := probe(t, mod, true, word)
					if got.FirstFailure != len(word) || !got.Sent {
						t.Fatalf("not a real counterexample: %+v", got)
					}
				} else {
					if word != nil {
						t.Fatalf("unexpected abstract failure %v", word)
					}
				}
			})
		}
	}
}

// Route A: serialize the discovered rows themselves as a closed relation.
// Reuse only the original concrete functions and projection, not the old May
// or its proof. There are no state restrictions, even on unreachable rows.
func simulationSource(t *testing.T, r relation, faulty bool) string {
	t.Helper()
	prefix, _, ok := strings.Cut(source(t, generationFile), "func may(")
	if !ok {
		t.Fatal("generation fixture lacks relation boundary")
	}
	var b strings.Builder
	b.WriteString(prefix)
	b.WriteString("func proposed(a Block, e Event, b Block) Bool {\n  match a {\n    Open => false\n")
	for i, row := range r {
		fmt.Fprintf(&b, "    %s => match e {\n", blockNames[i])
		for e, mask := range row {
			var targets []string
			for dst, name := range blockNames {
				if mask&(1<<dst) != 0 {
					targets = append(targets, "b == "+name)
				}
			}
			if len(targets) == 0 || mask >= 1<<blockCount {
				t.Fatalf("malformed row %d/%d: %d", i, e, mask)
			}
			fmt.Fprintf(&b, "      %s => %s\n", eventNames[e], strings.Join(targets, " || "))
		}
		b.WriteString("    }\n")
	}
	fmt.Fprintf(&b, `  }
}

law startBound() { project(initial(0), true) == Clear } proof { refl }
law reflects(s State) { safe(s) || !safeBlock(project(s, true)) } proof { match safe(s) }
law covers(s State, e Event) {
  proposed(project(s, true), e, project(step(s, e, %t), true))
} proof {
  match s.sent {
    true => match safe(s) { true | false => match e }
    false => match s.pending {
      true | false => match s.revoked {
        true | false => match s.current == s.request {
          true | false => match e {
            Issue | Revoke | Deliver => refl
            Advance => match s.current + 1 == s.request
          }
        }
      }
    }
  }
}
`, faulty)
	return b.String()
}

func checkSimulation(t *testing.T, r relation, faulty, precise bool) {
	t.Helper()
	text := simulationSource(t, r, faulty)
	out, status := checkGT(t, text)
	if status == 0 && out == "" {
		t.Log("Route A: start, reflection and transition containment checked without Z3")
	} else if precise && status == 1 && strings.Count(out, ": law ") == 1 &&
		strings.Contains(out, "law covers: stuck normal forms differ") &&
		strings.Contains(out, "no counterexample in 128 candidates") {
		// The bare branch split treats x==y and x+1==y as independent.
		// The other trial verifies the one-edge-larger relation; only that
		// relation is eligible as a checked simulation in this case.
		t.Log("Route A: UNKNOWN for the tighter SMT relation; no native certificate issued")
	} else {
		t.Fatalf("generated containment:\n%s", out)
	}
	// A generic diagnostic samples at most 128 inputs and can miss this
	// rare pair. Check the exact same damaged relation at the predecessor
	// constructed by the fixture's waiting equations. The extra law forces
	// the missing target without relying on a random diagnostic candidate.
	bad := r
	bad[staleBlock][2] &^= 1 << freshBlock
	refute := fmt.Sprintf(`
law missingTarget(g Int) {
  proposed(project(waiting(g, -1), true), Advance,
           project(step(waiting(g, -1), Advance, %t), true))
} proof { refl }
`, faulty)
	out, status = checkGT(t, simulationSource(t, bad, faulty)+refute)
	if status != 1 || !strings.Contains(out, "law covers: stuck normal forms differ") ||
		!strings.Contains(out, "law missingTarget: stuck normal forms differ") ||
		!strings.Contains(out, "counterexample: g = ") {
		t.Fatalf("missing successor not refuted: %s", out)
	}
	t.Log("Stale/Advance/Fresh omission refuted by a concrete missingTarget witness")
}
