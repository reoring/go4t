package conformance

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/reoring/go4t/replay"
)

// Only the phase is abstract state. The synchronous receiver's commit is a
// required effect of one command, even when the resulting phase is familiar.
type historyObservation struct {
	phase  string
	target string
}

var historyAlphabet = [...]string{"grant", "revoke", "restart", "regrant", "prepare", "commit"}

// Missing edges are disabled, not self-loops. Order comes from the alphabet.
var historyModel = map[string]map[string]historyObservation{
	"new":     {"grant": {"ready", ""}, "restart": {"new", ""}},
	"ready":   {"revoke": {"revoked", ""}, "restart": {"ready", ""}, "prepare": {"pending", ""}},
	"revoked": {"restart": {"revoked", ""}, "regrant": {"ready", ""}},
	"pending": {"revoke": {"revoked", ""}, "restart": {"ready", ""}, "commit": {"ready", "current"}},
}

type historyGrant struct {
	generation int
	target     string
	revoked    bool
}

// Two alternating grants suffice here: revoke drops all volatile references
// and a restart can restore only the last durable grant. One pending write.
type historyDetail struct {
	issued, cache historyGrant
	pending       string
}

func (d historyDetail) facts() map[string]bool {
	return map[string]bool{
		"cached":            d.cache.generation != 0,
		"generationMatches": d.cache.generation != 0 && d.cache.generation == d.issued.generation,
		"grantFresh":        d.cache.generation != 0 && !d.cache.revoked,
	}
}

type historyAdapter struct {
	historyDetail
	mutant    bool
	committed string // readback of this command only; never an input to the next
}

func (a *historyAdapter) Reset(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	*a = historyAdapter{mutant: a.mutant}
	return nil
}

func (a *historyAdapter) Apply(ctx context.Context, command string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	active := a.issued.generation != 0 && !a.issued.revoked
	var committed string
	switch {
	case command == "grant" && a.issued.generation == 0, command == "regrant" && a.issued.revoked:
		if a.issued.generation == 1 {
			a.issued = historyGrant{generation: 2, target: "blue"}
		} else {
			a.issued = historyGrant{generation: 1, target: "green"}
		}
		// Mutant mistakes a warm cache for evidence that this grant is current.
		if a.cache.generation == 0 || !a.mutant && a.cache.generation != a.issued.generation {
			a.cache = a.issued
		}
	case command == "revoke" && active:
		a.issued.revoked = true
		a.cache, a.pending = historyGrant{}, ""
	case command == "restart":
		a.cache, a.pending = a.issued, ""
	case command == "prepare" && active && a.pending == "":
		a.pending = a.cache.target
	case command == "commit" && a.pending != "":
		committed, a.pending = a.pending, ""
	default:
		return fmt.Errorf("disabled or unknown grant command %q", command)
	}
	a.committed = committed
	return nil
}

func (a *historyAdapter) Observe(ctx context.Context) (historyObservation, error) {
	if err := ctx.Err(); err != nil {
		return historyObservation{}, err
	}
	o := historyObservation{phase: "ready"}
	switch {
	case a.issued.generation == 0:
		o.phase = "new"
	case a.issued.revoked:
		o.phase = "revoked"
	case a.pending != "":
		o.phase = "pending"
	}
	if a.committed != "" {
		o.target = "old"
		if a.committed == a.issued.target {
			o.target = "current"
		}
	}
	return o, nil
}

// This is a test-owned comparison, not replay.Run's attributed model replay.
func historyStep(a replay.Adapter[historyObservation], command string) (historyObservation, error) {
	ctx := context.Background()
	var err error
	if command == "" {
		err = a.Reset(ctx)
	} else {
		err = a.Apply(ctx, command)
	}
	if err != nil {
		return historyObservation{}, err
	}
	return a.Observe(ctx)
}

func historyRun(a replay.Adapter[historyObservation], path []string) Result {
	// Preflight the whole plan, including any tail after a possible failure.
	phase := "new"
	for i, cmd := range path {
		next, ok := historyModel[phase][cmd]
		if !ok {
			return Result{Outcome: Invalid, Prefix: i + 1}
		}
		phase = next.phase
	}
	want := historyObservation{phase: "new"}
	for i := range len(path) + 1 {
		cmd := ""
		if i > 0 {
			cmd = path[i-1]
			want = historyModel[want.phase][cmd]
		}
		got, err := historyStep(a, cmd)
		if err != nil {
			return Result{Outcome: Inconclusive, Prefix: i}
		}
		if got.phase != want.phase {
			return Result{Outcome: Diverged, Prefix: i, Difference: Difference{Kind: "state", Field: "phase", Operation: cmd}}
		}
		if got.target != want.target {
			d := Difference{Kind: "effect", Field: "target", Operation: cmd}
			if want.target == "current" && got.target == "old" {
				d.Fault = "stale-grant"
			}
			return Result{Outcome: Diverged, Prefix: i, Difference: d}
		}
	}
	return Result{Outcome: Matched, Prefix: len(path)}
}

func historyProbe(path []string) Result {
	return historyRun(&historyAdapter{mutant: true}, path)
}

type historyPrefix struct {
	phase  string
	path   []string
	detail historyDetail
}

// BFS first visits each abstract phase by a shortest matching prefix. Count
// just that representative's outgoing transitions for the baseline. Continue
// through other concrete endpoints, never through a mismatching prefix.
func historyPrefixes(t *testing.T, mutant bool) []historyPrefix {
	t.Helper()
	var ready []historyPrefix
	queue := []historyPrefix{{phase: "new"}}
	seen := map[historyDetail]bool{{}: true}
	covered := map[string]bool{}
	edges, exercised, stale := 0, 0, 0
	for head := 0; head < len(queue); head++ {
		p := queue[head]
		if p.phase == "ready" {
			ready = append(ready, p)
		}
		for _, cmd := range historyAlphabet {
			want, ok := historyModel[p.phase][cmd]
			if !ok {
				continue
			}
			path := append(slices.Clip(p.path), cmd)
			a := &historyAdapter{mutant: mutant}
			r := historyRun(a, path)
			exercised++
			if !covered[p.phase] {
				if r.Outcome != Matched {
					t.Fatalf("shortest-prefix cover %v: %+v", path, r)
				}
				edges++
			}
			if mutant && r.Outcome == Diverged && r.Prefix == len(path) && r.Difference.Fault == "stale-grant" {
				stale++
				continue
			}
			if r.Outcome != Matched {
				t.Fatalf("mutant=%t path=%v: %+v", mutant, path, r)
			}
			if !seen[a.historyDetail] {
				seen[a.historyDetail] = true
				queue = append(queue, historyPrefix{want.phase, path, a.historyDetail})
			}
		}
		covered[p.phase] = true
	}
	total := 0
	for _, row := range historyModel {
		total += len(row)
	}
	if len(covered) != len(historyModel) || edges != total || total != 10 || len(ready) == 0 {
		t.Fatalf("incomplete abstract cover: phases=%v edges=%d/%d ready=%d", covered, edges, total, len(ready))
	}
	t.Logf("TESTED mutant=%t bound=2 alternating grants, 1 pending write; shortest prefixes: phases=%d/%d matched edges=%d/%d; detail BFS: endpoints=%d exercised=%d stale=%d", mutant, len(covered), len(historyModel), edges, total, len(seen), exercised, stale)
	return ready
}

// Explore the synchronous product from two matched ready endpoints. Both
// branches receive the same enabled input. A shared failure is not a split
// and cannot be used as a prefix. The first split is shortest by BFS order.
func historySeparator(t *testing.T, mutant bool, left, right historyPrefix) []string {
	t.Helper()
	type pair [2]historyDetail
	type node struct {
		pair   pair
		phase  string
		suffix []string
	}
	start := pair{left.detail, right.detail}
	queue := []node{{pair: start, phase: left.phase}}
	seen := map[pair]bool{start: true}
	for head := 0; head < len(queue); head++ {
		p := queue[head]
		for _, cmd := range historyAlphabet {
			want, ok := historyModel[p.phase][cmd]
			if !ok {
				continue
			}
			var next pair
			var got [2]historyObservation
			for i, d := range p.pair {
				a := &historyAdapter{historyDetail: d, mutant: mutant}
				o, err := historyStep(a, cmd)
				if err != nil || o.phase != want.phase {
					t.Fatalf("product %v + %s: got %+v, want %+v, err=%v", p.suffix, cmd, o, want, err)
				}
				got[i], next[i] = o, a.historyDetail
			}
			if got[0] != got[1] {
				return append(slices.Clip(p.suffix), cmd)
			}
			if got[0] == want && !seen[next] {
				seen[next] = true
				queue = append(queue, node{next, want.phase, append(slices.Clip(p.suffix), cmd)})
			}
		}
	}
	return nil
}

func historyContrasts(t *testing.T) []Contrast {
	t.Helper()
	var contrasts []Contrast
	for _, mutant := range []bool{false, true} {
		ready := historyPrefixes(t, mutant)
		left := ready[0]
		for _, right := range ready[1:] {
			suffix := historySeparator(t, mutant, left, right)
			if suffix == nil {
				continue
			}
			if !mutant || len(suffix) < 2 {
				t.Fatalf("unexpected split mutant=%t %v vs %v + %v", mutant, left.path, right.path, suffix)
			}
			l, r := slices.Concat(left.path, suffix), slices.Concat(right.path, suffix)
			bad := historyProbe(r)
			if historyProbe(l).Outcome != Matched || bad.Outcome != Diverged || bad.Prefix != len(r) || bad.Difference.Fault != "stale-grant" {
				t.Fatalf("split did not replay: %v vs %v: %+v", l, r, bad)
			}
			for _, path := range [][]string{l, r} {
				if got := historyRun(&historyAdapter{}, path); got.Outcome != Matched {
					t.Fatalf("guarded replay %v: %+v", path, got)
				}
			}
			c := Contrast{Left: left.path, Right: right.path, Suffix: suffix, BeforeLeft: left.detail.facts(), BeforeRight: right.detail.facts(), Difference: bad.Difference}
			t.Logf("ready: %v %v vs %v %v; shortest suffix=%v commit=current vs old", c.Left, c.BeforeLeft, c.Right, c.BeforeRight, c.Suffix)
			contrasts = append(contrasts, c)
		}
	}
	return contrasts
}

func TestHistorySeparatingSuffix(t *testing.T) {
	// Persist both orientations of the two grant slots as executable inputs,
	// independent of the search and its internal endpoint representation.
	witnesses := [][]string{
		{"grant", "revoke", "restart", "regrant"},
		{"grant", "revoke", "regrant", "revoke", "restart", "regrant"},
	}
	left, suffix := []string{"grant"}, []string{"prepare", "commit"}
	want := Difference{Kind: "effect", Field: "target", Operation: "commit", Fault: "stale-grant"}
	got := historyContrasts(t)
	if len(got) != len(witnesses) {
		t.Fatalf("contrasts: %+v", got)
	}
	a := &historyAdapter{mutant: true}
	for i, right := range witnesses {
		c := got[i]
		if !slices.Equal(c.Left, left) || !slices.Equal(c.Right, right) || !slices.Equal(c.Suffix, suffix) || c.Difference != want {
			t.Fatalf("wrong witness %d: %+v", i, c)
		}
		for _, fact := range []string{"generationMatches", "grantFresh"} {
			if v, ok := c.BeforeRight[fact]; !ok || v || !c.BeforeLeft[fact] {
				t.Fatalf("wrong pre-suffix %s: %+v", fact, c)
			}
		}
		path := slices.Concat(right, suffix)
		if r := historyRun(a, path); r != (Result{Outcome: Diverged, Difference: want, Prefix: len(path)}) {
			t.Fatalf("stale replay %v: %+v", path, r)
		}
		// Reuse the dirty adapter, including its last effect and stale cache.
		for _, clean := range [][]string{nil, slices.Concat(left, suffix), slices.Concat(right, []string{"restart"}, suffix)} {
			if r := historyRun(a, clean); r != (Result{Outcome: Matched, Prefix: len(clean)}) {
				t.Fatalf("fresh replay %v: %+v", clean, r)
			}
		}
		for _, invalid := range [][]string{{"regrant"}, {"grant", "commit"}, append(slices.Clip(path), "commit"), append(slices.Clip(path), "unknown")} {
			if r := historyProbe(invalid); r != (Result{Outcome: Invalid, Prefix: len(invalid)}) {
				t.Fatalf("accepted illegal plan %v: %+v", invalid, r)
			}
		}
	}
}
