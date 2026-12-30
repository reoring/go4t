package symbolic

import (
	"context"
	"fmt"
	"math/bits"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// B: start with all destinations, including for unreachable source blocks.
func elimFull() (r relation) {
	for from := range r {
		for e := range eventNames {
			r[from][e] = 1<<blockCount - 1
		}
	}
	return r
}

func elimSource(t *testing.T) string {
	prefix, _, ok := strings.Cut(source(t, generationFile), "func may(")
	if !ok {
		t.Fatal("missing generation model boundary")
	}
	return prefix
}

type elimCut struct {
	from  block
	event int
	mask  uint8
}

func (c elimCut) name() string {
	return fmt.Sprintf("exclude%s%s%d", blockNames[c.from], eventNames[c.event], c.mask)
}

// Open is outside the refined alphabet. The LHS returns Open except on an
// edge proposed for deletion, where it returns the offending destination.
// This lets a failed branch suggest a smaller group, never validate a cut.
func (c elimCut) law(dst *strings.Builder, faulty, split bool) {
	fmt.Fprintf(dst, `
law %s(s State) {
  (if project(s, true) == %s {
    match project(step(s, %s, %t), true) {
`, c.name(), blockNames[c.from], eventNames[c.event], faulty)
	for b, name := range blockNames {
		if c.mask&(1<<b) != 0 {
			fmt.Fprintf(dst, "      %s => %s\n", name, name)
		}
	}
	dst.WriteString(`      _ => Open
    }
  } else { Open }) == Open
} proof {`)
	if !split {
		dst.WriteString(" refl }\n")
		return
	}
	leaf := "refl"
	if eventNames[c.event] == "Advance" {
		leaf = "match s.current + 1 == s.request"
	}
	fmt.Fprintf(dst, `
  match s.sent {
    true => match safe(s)
    false => match s.pending {
      true | false => match s.revoked {
        true | false => match s.current == s.request {
          true | false => %s
        }
      }
    }
  }
}
`, leaf)
}

// Commit a whole batch only on a clean check within budget. In particular,
// absence of a diagnostic for a law in a failed batch is NOT proof.
func elimBatch(t *testing.T, ctx context.Context, r *relation, prefix string, cuts []elimCut, faulty, split bool) string {
	if ctx.Err() != nil {
		return ctx.Err().Error()
	}
	var src strings.Builder
	src.WriteString(prefix)
	for _, c := range cuts {
		c.law(&src, faulty, split)
	}
	out, code := checkGT(t, src.String())
	if ctx.Err() != nil {
		return ctx.Err().Error()
	}
	if code == 1 && out != "" {
		return out
	}
	if code != 0 || out != "" {
		t.Fatalf("unexpected elimination checker result %d: %s", code, out)
	}
	for _, c := range cuts {
		r[c.from][c.event] &^= c.mask
	}
	return ""
}

func elimSearch(t *testing.T, prefix string, faulty, grouped bool) relation {
	start := time.Now()
	r := elimFull()
	var cuts []elimCut
	for from := range blockCount {
		for e, mask := range r[from] {
			if grouped {
				cuts = append(cuts, elimCut{from, e, mask})
			} else {
				for b := range blockCount {
					cuts = append(cuts, elimCut{from, e, 1 << b})
				}
			}
		}
	}
	attempts := 0
	for round := 1; ; round++ {
		attempts += len(cuts)
		out := elimBatch(t, context.Background(), &r, prefix, cuts, faulty, true)
		if out == "" {
			removed := 0
			for _, c := range cuts {
				removed += bits.OnesCount8(c.mask)
			}
			const full = len(blockNames) * len(eventNames) * len(blockNames)
			t.Logf("B faulty=%t grouped=%t batches=%d exclusion laws attempted=%d accepted=%d cuts=%d retained=%d/%d elapsed=%s", faulty, grouped, round, attempts, len(cuts), removed, full-removed, full, time.Since(start))
			if grouped {
				var example strings.Builder
				cuts[0].law(&example, faulty, true)
				t.Logf("B one accepted law excluded %d destinations:%s", bits.OnesCount8(cuts[0].mask), example.String())
			}
			return r
		}

		// Retry every surviving proposal, including ones with no error. Each
		// failure shrinks a mask strictly, so this cannot loop on UNKNOWN.
		next := cuts[:0]
		failed := 0
		for _, c := range cuts {
			_, diagnostic, stuck := strings.Cut(out, ": law "+c.name()+": stuck normal forms differ")
			if stuck {
				failed++
				diagnostic, _, _ = strings.Cut(diagnostic, ": law ")
				_, lhs, _ := strings.Cut(diagnostic, "\nLHS: ")
				value, _, _ := strings.Cut(lhs, "\n")
				b := slices.Index(blockNames[:], value)
				if b < 0 || c.mask&(1<<b) == 0 {
					continue // no usable hint: keep the entire group
				}
				c.mask &^= 1 << b
			}
			if c.mask != 0 {
				next = append(next, c)
			}
		}
		if failed == 0 || failed != strings.Count(out, ": law ") || len(next) == 0 {
			t.Fatalf("unexpected exclusion failure: %s", out)
		}
		cuts = next
	}
}

var elimCache sync.Map // faulty -> relation (arrays returned by value)

func proofMay(t *testing.T, faulty bool) relation {
	t.Helper()
	if cached, ok := elimCache.Load(faulty); ok {
		return cached.(relation)
	}
	prefix := elimSource(t)
	individual := elimSearch(t, prefix, faulty, false)
	grouped := elimSearch(t, prefix, faulty, true)
	if individual != grouped {
		t.Fatalf("B faulty=%t individual=%v grouped=%v", faulty, individual, grouped)
	}
	elimCache.Store(faulty, grouped)
	return grouped
}

func TestEliminateGeneration(t *testing.T) {
	for _, faulty := range []bool{false, true} {
		r := proofMay(t, faulty)
		reached, edges, path := r.closure()
		var want []string
		if faulty {
			want = []string{"Issue", "Advance", "Deliver"}
		}
		if !slices.Equal(path, want) || !r.has(staleBlock, 2, freshBlock) || !r.has(staleBlock, 2, staleBlock) {
			t.Fatalf("B faulty=%t path=%v Stale/Advance=%05b", faulty, path, r[staleBlock][2])
		}
		t.Logf("B faulty=%t reached=%v edges=%d candidate=%v residual Fresh/Advance/Fresh=%t (equality splits need not relate consecutive generations)", faulty, reached, edges, path, r.has(freshBlock, 2, freshBlock))
	}
}

func TestEliminateUnproved(t *testing.T) {
	prefix := elimSource(t)
	// Force the rare stale-to-fresh case via the original compressed history.
	out, code := checkGT(t, prefix+`
law falseRemoval(g Int) {
  (project(waiting(g, -1), true) != Stale || project(step(waiting(g, -1), Advance, false), true) != Fresh) == true
}
`)
	if code != 1 || strings.Count(out, ": law ") != 1 || !strings.Contains(out, "law falseRemoval: stuck normal forms differ") ||
		!strings.Contains(out, "counterexample: g = ") || !strings.Contains(out, "LHS: false\n  RHS: true") {
		t.Fatalf("wanted a concrete refutation of Stale/Advance/Fresh exclusion: %s", out)
	}
	r := elimFull()
	cuts := []elimCut{{clearBlock, 0, 1 << badBlock}}
	out = elimBatch(t, context.Background(), &r, prefix, cuts, false, false)
	if r != elimFull() || !strings.Contains(out, "law "+cuts[0].name()+": stuck normal forms differ") || !strings.Contains(out, "no counterexample in 128 candidates") {
		t.Fatalf("refl alone must leave the edge intact: %s", out)
	}
	expired, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	if out := elimBatch(t, expired, &r, prefix, cuts, false, true); out != context.DeadlineExceeded.Error() || r != elimFull() {
		t.Fatalf("expired proof budget must leave the edge intact: %s", out)
	}
	if out := elimBatch(t, context.Background(), &r, prefix, cuts, false, true); out != "" || r.has(clearBlock, 0, badBlock) {
		t.Fatalf("same exclusion with case splits and budget: %s", out)
	}
	t.Log("B Stale/Advance/Fresh false removal refuted; Clear/Issue/Bad cuts: stuck=0 expired=0 checked=1")
}
