//go:build conformancepoc

package finalizer_test

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	poc "github.com/reoring/go4t/cmd/go4t/testdata/conformance"
	"github.com/reoring/go4t/replay"
	"github.com/reoring/go4t/verify"
)

type abstractionInput struct {
	from int
	cmd  string
}

// Follow unused quotient edges, taking loops before leaving a class. When
// stuck, reset and use the next representative's shortest access sequence.
func (g abstractionGraph) cover(class []int, commands []string) [][]string {
	used := make(map[abstractionInput]bool)
	pick := func(i int) string {
		choice := ""
		for _, cmd := range commands {
			e, ok := g[i].edges[cmd]
			if !ok || used[abstractionInput{i, cmd}] {
				continue
			}
			choice = cmd
			if class[e.to] == i {
				break
			}
		}
		return choice
	}
	var paths [][]string
	for i, n := range g {
		if class[i] != i {
			continue
		}
		for cmd := pick(i); cmd != ""; cmd = pick(i) {
			path := slices.Clone(n.access)
			at := i
			for cmd != "" {
				used[abstractionInput{at, cmd}] = true
				path = append(path, cmd)
				at = class[g[at].edges[cmd].to]
				cmd = pick(at)
			}
			paths = append(paths, path)
		}
	}
	return paths
}

type abstractionCoverage struct {
	product, quotient        map[abstractionInput]bool
	detail, direct           map[abstractionDetail]bool
	commands, passes, events int
}

// Lift from the actual reset point, not a chosen representative at each
// step. Replay the declared words on the emitted model without its BFS table
// and check every intermediate edge, including those hidden by Reconcile.
func (g abstractionGraph) lift(t *testing.T, r *poc.Reference, class []int, paths [][]string) abstractionCoverage {
	words := make([][]string, len(paths))
	for i, path := range paths {
		for _, cmd := range path {
			words[i] = append(words[i], strings.Fields(confSteps[cmd].events)...)
		}
	}
	rows := r.Replay(t, words)
	cov := abstractionCoverage{
		product: make(map[abstractionInput]bool), quotient: make(map[abstractionInput]bool),
		detail: make(map[abstractionDetail]bool), direct: make(map[abstractionDetail]bool),
	}
	for i, path := range paths {
		if len(rows[i]) != len(words[i])+1 || rows[i][0] != r.States[0] {
			t.Fatalf("incomplete model replay: %v", path)
		}
		at, offset := 0, 0
		for _, cmd := range path {
			n, rep := g[at], g[class[at]]
			e, ok := n.edges[cmd]
			q, enabled := rep.edges[cmd]
			if !ok || !enabled || !maps.Equal(n.label, rep.label) || len(n.edges) != len(rep.edges) ||
				e.budget != q.budget || !slices.Equal(e.marks, q.marks) || class[e.to] != class[q.to] {
				t.Fatalf("cannot lift %s at product %d/class %d in %v", cmd, at, class[at], path)
			}
			cov.commands++
			if confSteps[cmd].plan != "" {
				cov.passes++
			}
			cov.product[abstractionInput{at, cmd}] = true
			cov.quotient[abstractionInput{class[at], cmd}] = true
			from := n.point.row
			for _, d := range e.detail {
				if d.from != from || r.Events[d.event] != words[i][offset] || r.States[from] != rows[i][offset] {
					t.Fatalf("wrong provenance at event %d in %v", offset, path)
				}
				cov.detail[d] = true
				if len(e.detail) == 1 {
					cov.direct[d] = true
				}
				from = r.Next[from][d.event]
				offset++
			}
			at = e.to
			if g[at].point.row != from || r.States[from] != rows[i][offset] {
				t.Fatalf("wrong endpoint after %s in %v", cmd, path)
			}
		}
		if offset != len(words[i]) {
			t.Fatalf("unconsumed events in %v", path)
		}
		cov.events += offset
	}
	return cov
}

// Exercise both histories on fresh adapters even if the model cannot tell
// them apart. Also find a counterexample to quotienting *before* adding the
// fixture: identical reference state, different available next command.
func (g abstractionGraph) probes(t *testing.T, class []int) [][]string {
	var paths [][]string
	pair := func(left, right, suffix []string) {
		paths = append(paths, slices.Concat(left, suffix), slices.Concat(right, suffix))
		t.Logf("retaining both histories %v vs %v with common suffix %v", left, right, suffix)
	}
	cached := make(map[int]int)
	for i, n := range g {
		if _, ok := n.edges["stale-uid"]; ok {
			cached[n.point.row] = i
		}
	}
	split, merged, queued := false, false, false
	for i, n := range g {
		if j, ok := cached[n.point.row]; !split && ok && !n.point.cap.cache {
			if _, enabled := n.edges["stale-uid"]; enabled || class[i] == class[j] {
				t.Fatal("same reference row hid the stale-UID capability")
			}
			t.Logf("row %d: stale-uid enabled after %v; UNSUPPORTED after %v (RV also changed); classes %d/%d", n.point.row, g[j].access, n.access, class[j], class[i])
			paths = append(paths, slices.Concat(g[j].access, []string{"stale-uid"}))
			split = true
		}
		rep := g[class[i]]
		if _, ok := n.edges["release"]; !merged && ok && n.point.row != rep.point.row {
			pair(n.access, rep.access, []string{"restart", "release"})
			t.Logf("distinct rows %d/%d merged into class %d", n.point.row, rep.point.row, class[i])
			merged = true
		}
		if closeEdge, ok := n.edges["close"]; !queued && ok && n.point.cap.queued {
			lost, ok := n.edges["lost-close"]
			if !ok || lost.to != closeEdge.to || slices.Equal(lost.marks, closeEdge.marks) {
				t.Fatal("missing acknowledgement contrast at the same endpoint")
			}
			for _, word := range []string{"Submit", "DeliverApply LoseReply", "Observe Submit DeliverClose", "Observe Submit DeliverClose ReceiveReply"} {
				for cmd := range n.edges {
					if strings.HasPrefix(word+" ", confSteps[cmd].events+" ") {
						t.Fatalf("unexpected cut %s for %s at %v", cmd, word, n.access)
					}
				}
			}
			t.Logf("UNSUPPORTED after %v: standalone Submit, dispatch before fence, stopping inside atomic Close or async overlay on Granted", n.access)
			pair(slices.Concat(n.access, []string{"close"}), slices.Concat(n.access, []string{"lost-close"}), []string{"restart", "release", "late-delivery"})
			queued = true
		}
	}
	if !split || !merged || !queued {
		t.Fatalf("missing capability split=%t, merged originals=%t or queued histories=%t", split, merged, queued)
	}
	return paths
}

func abstractionDelta[K comparable](before, after map[K]bool) string {
	common := 0
	for k := range before {
		if after[k] {
			common++
		}
	}
	return fmt.Sprintf("+%d/-%d", len(after)-common, len(before)-common)
}

func TestAbstractionCommands(t *testing.T) {
	r := poc.LoadFinalizer(t, "../..")
	file, pin := confGenerate(t, r)
	data, err := os.ReadFile(file)
	must(t, err)
	suite, err := replay.DecodeSuite(data, pin)
	must(t, err)
	commands := slices.Sorted(maps.Keys(confSteps))
	g := abstractionProduct(t, r, suite, commands)
	class := g.minimize()
	rows, labels := make(map[int]bool), make(map[string]bool)
	edges, classes, qEdges, byDomain := 0, 0, 0, 0
	for i, n := range g {
		rows[n.point.row] = true
		edges += len(n.edges)
		for cmd := range n.edges {
			labels[cmd] = true
		}
		if class[i] == i {
			classes++
			qEdges += len(n.edges)
			// Independent lower bound for this fixture: every pair already
			// differs on the empty word or an available command. Do not
			// use successor class IDs to justify a distinction.
			for j, other := range g[:i] {
				if class[j] != j || !maps.Equal(n.label, other.label) {
					continue
				}
				if maps.EqualFunc(n.edges, other.edges, func(_, _ abstractionEdge) bool { return true }) {
					t.Fatalf("no label/domain separator for classes %d and %d", i, j)
				}
				byDomain++
			}
		}
	}
	if len(labels) != len(commands) {
		t.Fatalf("not all fixture commands reachable: %v", labels)
	}
	t.Logf("reachable reference %d states/%d edges; %d boundary rows x capabilities -> %d reachable products/%d command edges (%d labels); quotient %d classes/%d command edges", suite.Counts.States, suite.Counts.Transitions, len(rows), len(g), edges, len(labels), classes, qEdges)
	t.Logf("quotient pairs distinguished by initial observation: %d; by enabled command: %d", classes*(classes-1)/2-byDomain, byDomain)
	t.Log("bounds: one fixed grant, one queued Apply, Absent-only async Close, one valid-to-invalid edit, compatible same-RV snapshot; restart reopens disk Store only")

	run := func(name string, paths [][]string) abstractionCoverage {
		t.Helper()
		cov := g.lift(t, r, class, paths)
		got := confRunAPI(t, file, pin, "finalizer-v1", paths)
		c := got.Coverage
		if got.Outcome != replay.Matched || got.Verdict != verify.Tested || c.Model != suite.Counts ||
			c.Traces != len(paths) || c.Commands != cov.commands || c.Checkpoints != len(paths)+cov.commands ||
			c.Mapped != len(cov.detail) || c.Traversed != len(cov.detail) || c.Observed != len(cov.direct) || c.Matched != len(cov.direct) {
			t.Fatalf("%s: path %v: %+v", name, paths[got.Trace], got)
		}
		t.Logf("%s %s: %d traces, %d commands (%d Reconcile), %d events, %d checkpoints matched; unique product %d/%d, quotient %d/%d, mapped=%d traversed=%d directly observed=%d matched=%d, faults=%d", name, got.Verdict, c.Traces, c.Commands, cov.passes, cov.events, c.Checkpoints, len(cov.product), edges, len(cov.quotient), qEdges, c.Mapped, c.Traversed, c.Observed, c.Matched, c.Faults)
		return cov
	}
	var baseline [][]string
	for _, name := range slices.Sorted(maps.Keys(confScenarios)) {
		baseline = append(baseline, confScenarios[name])
	}
	base := run("five scenarios", baseline)
	cover := g.cover(class, commands)
	generated := run("quotient cover", cover)
	if len(generated.quotient) != qEdges {
		t.Fatal("incomplete quotient cover")
	}
	delta := func(name string) {
		t.Logf("%s vs baseline (new/omitted): product %s, quotient %s, traversed %s, observed and matched %s", name, abstractionDelta(base.product, generated.product), abstractionDelta(base.quotient, generated.quotient), abstractionDelta(base.detail, generated.detail), abstractionDelta(base.direct, generated.direct))
	}
	delta("quotient cover")

	// A covered quotient edge need not cover all its concrete origins.
	// Exercise those separately, without discarding either history probe.
	probes := g.probes(t, class)
	more := probes
	for i, n := range g {
		for _, cmd := range commands {
			if _, ok := n.edges[cmd]; ok && !generated.product[abstractionInput{i, cmd}] {
				more = append(more, slices.Concat(n.access, []string{cmd}))
			}
		}
	}
	extra := run("remaining origins + retained histories", more)
	t.Logf("MATCHED on separate resets, including UID rejection and delayed delivery: %v", probes)
	maps.Copy(generated.product, extra.product)
	maps.Copy(generated.detail, extra.detail)
	maps.Copy(generated.direct, extra.direct)
	if len(generated.product) != edges || len(generated.detail) <= len(base.detail) || len(generated.direct) <= len(base.direct) {
		t.Fatal("incomplete product or no gain over baseline")
	}
	delta("all generated")
	traces, applied := len(cover)+len(more), generated.commands+extra.commands
	t.Logf("all generated: %d traces, %d commands (%d Reconcile), %d events, %d matched checkpoints including resets", traces, applied, generated.passes+extra.passes, generated.events+extra.events, traces+applied)
	t.Logf("generated union MATCHED: %d/%d product, %d/%d quotient, %d/%d reference edges traversed (%d outside capability), %d directly observed and matched; %d grouped only. No intermediate implementation observations.", len(generated.product), edges, len(generated.quotient), qEdges, len(generated.detail), suite.Counts.Transitions, suite.Counts.Transitions-len(generated.detail), len(generated.direct), len(generated.detail)-len(generated.direct))
}
