package symbolic

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// E: keep the predicates fixed and vary the storage underneath them. Cut
// before the fixtures' hand-written may functions: neither the search nor
// the laws below consult them. The original projections are proof subjects.
func scaleDetail(t *testing.T, file string) string {
	t.Helper()
	model, _, ok := strings.Cut(source(t, file), "\nfunc may(")
	if !ok {
		t.Fatalf("missing detail/table boundary in %s", file)
	}
	return model
}

func scaleHistory(t *testing.T, width int) string {
	model := scaleDetail(t, historyFile)
	if width == 64 {
		model += `
law zero(s State, f Bool) { step(s, Zero, f) == s{history: s.history + s.history} }
law one(s State, f Bool) { step(s, One, f) == s{history: s.history + s.history + 1} }
`
	} else {
		// One fresh bit enters at b0; *each* old position except the
		// oldest moves one place. The two whole-state equations justify
		// writing any word, oldest bit first, in exactly width events.
		var fields, zeros, tail, expected strings.Builder
		for i := range width {
			if i != 0 {
				fields.WriteString(", ")
				zeros.WriteString(", ")
				fmt.Fprintf(&tail, ", h.b%d", i-1)
				fmt.Fprintf(&expected, ", s.history.b%d", i-1)
			}
			fmt.Fprintf(&fields, "b%d: Bool", i)
			zeros.WriteString("false")
		}
		model = strings.NewReplacer(
			"type State =", "type Word = {"+fields.String()+"}\ntype State =",
			"history: Int", "history: Word",
			"State(Idle, 0)", "State(Idle, Word("+zeros.String()+"))",
			"s.history * 2 + 1", "push(s.history, true)",
			"s.history * 2", "push(s.history, false)",
		).Replace(model)
		model += fmt.Sprintf(`
func push(h Word, bit Bool) Word { Word(bit%s) }
law zero(s State, f Bool) { step(s, Zero, f) == s{history: Word(false%s)} }
law one(s State, f Bool) { step(s, One, f) == s{history: Word(true%s)} }
`, tail.String(), expected.String(), expected.String())
	}
	return model + `
func begin() State { initial() }
func view(s State) Block { project(s, View(true, true)) }
law reflect(s State) { !safeBlock(view(s)) || safe(s) } proof { match s.phase }
`
}

func scaleGeneration(t *testing.T, width int) string {
	model := scaleDetail(t, generationFile)
	if width == 196 {
		// Preserve the four inputs. Before Issue, an optional empty
		// Deliver writes the extra bit and Revoke^h writes the extra Int.
		// Neither can affect generation comparisons or the safety monitor.
		model = strings.NewReplacer(
			"sent: Bool}", "sent: Bool, ticks: Int, mark: Bool}",
			"State(g, 0, false, false, false)", "State(g, 0, false, false, false, 0, false)",
			"State(g + n, g, true, false, false)", "State(g + n, g, true, false, false, 0, false)",
			"Revoke => s{revoked: true}", "Revoke => s{revoked: true, ticks: s.ticks + 1}",
			"Deliver => s{pending: false,", "Deliver => s{pending: false, mark: !s.mark,",
		).Replace(model)
		model += `
law toggle(g Int, f Bool) {
  step(initial(g), Deliver, f) == State(g, 0, false, false, false, 0, true)
}
law tick(g Int, r Bool, h Int, b Bool, f Bool) {
  step(State(g, 0, false, r, false, h, b), Revoke, f) == State(g, 0, false, true, false, h + 1, b)
}
law remember(g Int, r Bool, h Int, b Bool, f Bool) {
  step(State(g, 0, false, r, false, h, b), Issue, f) == State(g, g, true, false, false, h, b)
}
law advanceWide(g Int, n Int, h Int, b Bool, f Bool) {
  step(State(g + n, g, true, false, false, h, b), Advance, f) == State(g + (n + 1), g, true, false, false, h, b)
}
`
	}
	return model + `
func begin() State { initial(0) }
func view(s State) Block { project(s, true) }
law reflect(s State) { safe(s) || !safeBlock(view(s)) } proof { match safe(s) }
`
}

// Fixed control transfer, independent of the number of omitted bits. In
// history allow an extra stutter on Issue. For generations forget the result
// of comparing the incremented current to the request. Keep *both* targets.
func scalePost(history, faulty bool, a, e string) []string {
	if a == "Bad" || a == "Delivered" {
		return []string{a}
	}
	if history {
		switch e {
		case "Issue":
			if a != "Pending" {
				return []string{a, "Pending"}
			}
		case "Revoke":
			if a == "Pending" {
				if faulty {
					return []string{"Expired"}
				}
				return []string{"Clear"}
			}
		case "Deliver":
			if a == "Expired" {
				return []string{"Bad"}
			}
			return []string{"Clear"}
		}
		return []string{a}
	}
	switch e {
	case "Issue":
		return []string{"Fresh"}
	case "Advance":
		if a == "Fresh" || a == "Stale" {
			return []string{"Fresh", "Stale"}
		}
	case "Deliver":
		if a == "Fresh" {
			return []string{"Delivered"}
		}
		if faulty && a == "Stale" {
			return []string{"Bad"}
		}
	}
	return []string{"Clear"}
}

type scaleArc struct{ event, to string }

type scaleWork struct{ predicates, events, states, edges, visits int }

// Enumerate only predicate blocks and event labels. Emit the very same
// rows (including unreachable sources) for the universal containment law.
func scaleSearch(history, faulty bool) (scaleWork, []scaleArc, string) {
	blocks, events := blockNames[:], eventNames[:]
	if history {
		blocks = []string{"Clear", "Pending", "Expired", "Bad"}
		events = []string{"Issue", "Revoke", "Deliver", "Zero", "One"}
	}
	var table strings.Builder
	table.WriteString("\nfunc covers(a Block, e Event, b Block) Bool { match a {\n")
	rows := make(map[string][]scaleArc, len(blocks))
	for _, a := range blocks {
		fmt.Fprintf(&table, "%s => match e {\n", a)
		for _, e := range events {
			fmt.Fprintf(&table, "%s => ", e)
			for i, b := range scalePost(history, faulty, a, e) {
				rows[a] = append(rows[a], scaleArc{e, b})
				if i != 0 {
					table.WriteString(" || ")
				}
				fmt.Fprintf(&table, "b == %s", b)
			}
			table.WriteString("\n")
		}
		table.WriteString("}\n")
	}
	if !history {
		table.WriteString("Open => false\n") // absent from the refined view
	}
	table.WriteString("} }\n")

	// One predicate per non-default block: Bad plus Pending/Expired or
	// Delivered/Fresh/Stale. No refinement loop in this controlled trial.
	work := scaleWork{predicates: len(blocks) - 1, events: len(events)}
	queue := []string{"Clear"}
	paths := map[string][]scaleArc{"Clear": nil}
	for i := 0; i < len(queue); i++ {
		from := queue[i]
		work.edges += len(rows[from])
		for _, arc := range rows[from] {
			if _, seen := paths[arc.to]; !seen {
				paths[arc.to] = append(slices.Clip(paths[from]), arc)
				queue = append(queue, arc.to)
			}
		}
	}
	work.states = len(queue)
	return work, paths["Bad"], table.String()
}

const scaleGenerationProof = `match s.sent {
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
}`

// Closed terms replay actual steps, not abstract rows. Check the projection
// and the independent safety monitor at every prefix, including the start.
func scaleLaws(history, faulty bool, path []scaleArc) (string, int) {
	proof := scaleGenerationProof
	if history {
		proof = "match s.phase { Idle | Queued | Stale | Leaked => match e }"
	}
	var laws strings.Builder
	fmt.Fprintf(&laws, `
law startIncluded() { view(begin()) == Clear }
law contained(s State, e Event) {
  covers(view(s), e, view(step(s, e, %t)))
} proof { %s }
func replay() Bool {
  let s0 = begin()
`, faulty, proof)
	if !faulty {
		// Exercise successful progress as well as the guarded rejection.
		if history {
			path = []scaleArc{{"Issue", "Pending"}, {"One", "Pending"}, {"Zero", "Pending"}, {"Deliver", "Clear"},
				{"Issue", "Pending"}, {"Revoke", "Clear"}, {"Deliver", "Clear"}}
		} else {
			path = []scaleArc{{"Deliver", "Clear"}, {"Revoke", "Clear"}, {"Issue", "Fresh"}, {"Advance", "Stale"},
				{"Deliver", "Clear"}, {"Issue", "Fresh"}, {"Deliver", "Delivered"}}
		}
	}
	for i, arc := range path {
		fmt.Fprintf(&laws, "  let s%d = step(s%d, %s, %t)\n", i+1, i, arc.event, faulty)
	}
	laws.WriteString("  safe(s0) && (view(s0) == Clear)")
	for i, arc := range path {
		neg := ""
		if faulty && i == len(path)-1 {
			neg = "!"
		}
		fmt.Fprintf(&laws, " && %ssafe(s%d) && (view(s%d) == %s)", neg, i+1, i+1, arc.to)
	}
	laws.WriteString("\n}\nlaw replayTrace() { replay() }\n")
	return laws.String(), len(path) + 1
}

// Linux wait4 reports ru_maxrss in KiB for this checker invocation. This is
// not the peak of the parent Go test, the CLI build or the entire suite.
func scaleCheck(t *testing.T, text string) (time.Duration, int64) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "scale.gt")
	if err := os.WriteFile(file, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli, "check", file)
	cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(file))
	start := time.Now()
	out, err := cmd.CombinedOutput()
	elapsed := time.Since(start)
	if err != nil || len(out) != 0 {
		t.Fatalf("check: %v: %s", err, out)
	}
	return elapsed, cmd.ProcessState.SysUsage().(*syscall.Rusage).Maxrss
}

func TestScaleDomains(t *testing.T) {
	for _, faulty := range []bool{false, true} {
		baseline := make(map[bool]scaleWork)
		for _, trial := range []struct {
			name    string
			width   int
			history bool
		}{
			{"phase+20Bool", 20, true}, {"phase+40Bool", 40, true}, {"phase+100Bool", 100, true},
			{"phase+Int64", 64, true}, {"2Int+3Bool", 131, false}, {"3Int+4Bool", 196, false},
		} {
			t.Run(fmt.Sprintf("%s/faulty=%t", trial.name, faulty), func(t *testing.T) {
				width, history := trial.width, trial.history
				start := time.Now()
				work, bad, table := scaleSearch(history, faulty)
				search := time.Since(start)
				if (bad != nil) != faulty {
					t.Fatalf("unexpected abstract violation path %v", bad)
				}
				var model string
				domain, lower := width, width-3
				if history {
					model = scaleHistory(t, width)
					// Four phases; at least Idle and Queued admit every word.
					domain, lower = width+2, width+1
				} else {
					// Advance^g [Deliver? Revoke^h] Issue Advance^n reaches
					// every pending pair (g+n,g), plus every optional (h,mark).
					model = scaleGeneration(t, width)
				}
				laws, visits := scaleLaws(history, faulty, bad)
				work.visits = visits
				if first, ok := baseline[history]; ok && work != first {
					t.Fatalf("control/replay work changed: %+v vs %+v", work, first)
				}
				baseline[history] = work
				// A reached row must really branch; the product of the
				// omitted fields must not appear in the state queue.
				if visits > 8 || work.states > work.predicates+1 || work.edges <= work.states*work.events {
					t.Fatalf("unexpected search or replay size: %+v", work)
				}
				text := model + table + laws
				checked, peak := scaleCheck(t, text)
				total := time.Since(start)
				t.Logf("domain=2^%d reachable>=2^%d concrete_replay_visits(incl_repeats)=%d predicates=%d reached=%d edges=%d refinements=0(fixed) ordinary_laws=%d source_bytes=%d bad_path=%v",
					domain, lower, visits, work.predicates, work.states, work.edges, strings.Count(text, "\nlaw "), len(text), bad)
				t.Logf("table_and_BFS=%s checker_wall(incl_replay)=%s checker_peak_KiB=%d total_wall=%s", search, checked, peak, total)
			})
		}
	}
}
