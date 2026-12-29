package conformance

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// cover uses the first shortest access path in source event order. A BFS
// tree edge is already tested on the way to its descendants' outgoing edges:
// every leaf of this finite tree has the full alphabet of non-tree edges.
func cover(r *Reference) [][]string {
	prefix := make([][]string, len(r.Next))
	prefix[0] = []string{}
	queue := make([]int, 1, len(r.Next))
	paths := make([][]string, 0, len(r.Next)*(len(r.Events)-1)+1)
	for head := 0; head < len(queue); head++ {
		from := queue[head]
		p := prefix[from]
		for j, to := range r.Next[from] {
			path := make([]string, len(p)+1)
			copy(path, p)
			path[len(p)] = r.Events[j]
			if prefix[to] == nil {
				prefix[to] = path
				queue = append(queue, to)
			} else {
				paths = append(paths, path)
			}
		}
	}
	return paths
}

type genSuite struct {
	paths    [][]string
	replay   [][]State
	complete bool // A bounded run cannot claim completion, even with a full-looking table.
}

type genCounts struct {
	states, edges, loops, paths, steps, longest int
}

// genCheck derives coverage from executed prefixes, not the generator's
// discovery order, completion flag, path count or claimed destinations.
func genCheck(r *Reference, suite genSuite) (genCounts, error) {
	var c genCounts
	if !suite.complete {
		return c, fmt.Errorf("bounded or incomplete generation")
	}
	alphabet := []string{
		"Observe", "Submit", "Authorize", "DeliverApply", "DeliverClose", "FinishClose",
		"ReceiveReply", "LoseReply", "Delete", "LoseDatabase", "EditSpec", "ReadFailed",
		"Restart", "Replace", "StaleRead",
	}
	if len(r.States) != 748 || len(r.Next) != len(r.States) || !slices.Equal(r.Events, alphabet) {
		return c, fmt.Errorf("wrong model denominator: %d states, %d rows, events %v", len(r.States), len(r.Next), r.Events)
	}
	states := make(map[State]bool, len(r.States))
	for i, s := range r.States {
		if states[s] || len(r.Next[i]) != len(alphabet) {
			return c, fmt.Errorf("duplicate state or malformed row %d", i)
		}
		states[s] = true
	}
	if len(suite.paths) != len(suite.replay) {
		return c, fmt.Errorf("incomplete replay: %d paths, %d runs", len(suite.paths), len(suite.replay))
	}
	column := make(map[string]int, len(alphabet))
	for j, event := range alphabet {
		column[event] = j
	}
	seen := make([]bool, len(r.States)*len(alphabet))
	prefix := make([][]string, len(r.States))
	for i, path := range suite.paths {
		got := suite.replay[i]
		if len(path) == 0 || len(got) != len(path)+1 {
			return c, fmt.Errorf("path %d: %d events, %d observations", i, len(path), len(got))
		}
		if got[0] != r.States[0] {
			return c, fmt.Errorf("path %d: wrong initial state", i)
		}
		from := 0
		for k, event := range path {
			j, ok := column[event]
			if !ok {
				return c, fmt.Errorf("path %d: unknown event %q", i, event)
			}
			to := r.Next[from][j]
			if to < 0 || to >= len(r.States) || got[k+1] != r.States[to] {
				return c, fmt.Errorf("path %d prefix %d: wrong target for %d/%s", i, k+1, from, event)
			}
			if prefix[from] == nil {
				prefix[from] = path[:k]
				c.states++
			} else if !slices.Equal(prefix[from], path[:k]) {
				return c, fmt.Errorf("multiple access paths to state %d", from)
			}
			// Only after checking the target is (source, label) a unique edge.
			id := from*len(alphabet) + j
			if !seen[id] {
				seen[id] = true
				c.edges++
				if from == to {
					c.loops++
				}
			}
			from = to
		}
		c.paths++
		c.steps += len(path)
		c.longest = max(c.longest, len(path))
	}
	// The witnessed lengths are shortest iff no reachable edge improves one.
	for from, row := range r.Next {
		for j, to := range row {
			if !seen[from*len(alphabet)+j] {
				return c, fmt.Errorf("missing %d/%s: covered %d/%d edges", from, alphabet[j], c.edges, len(seen))
			}
			if len(prefix[to]) > len(prefix[from])+1 {
				return c, fmt.Errorf("shorter access via %d/%s to %d", from, alphabet[j], to)
			}
		}
	}
	if c.paths != c.edges-(c.states-1) {
		return c, fmt.Errorf("redundant paths: %d for %d non-tree edges", c.paths, c.edges-c.states+1)
	}
	if !slices.EqualFunc(suite.paths, cover(r), slices.Equal[[]string]) {
		return c, fmt.Errorf("non-deterministic path order or contents")
	}
	return c, nil
}

func TestTraceCover(t *testing.T) {
	r := LoadFinalizer(t, "../../../..")
	paths := cover(r)
	runs := r.Replay(t, paths)
	full := genSuite{paths, runs, true}
	c, err := genCheck(r, full)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Finalizer model only: %d states, %d unique labeled edges (%d self-loops), %d paths, %d steps, max length %d; identical regeneration, every prefix replayed", c.states, c.edges, c.loops, c.paths, c.steps, c.longest)

	reject := func(name, want string, model *Reference, suite genSuite) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			if _, err := genCheck(model, suite); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("got %v, want rejection containing %q", err, want)
			}
		})
	}
	bad := *r
	bad.States, bad.Next = r.States[:747], r.Next[:747]
	reject("bounded model", "denominator", &bad, full)
	bad = *r
	bad.Events = slices.Clone(r.Events)
	observe, authorize := slices.Index(r.Events, "Observe"), slices.Index(r.Events, "Authorize")
	bad.Events[authorize] = "Observe" // One label with two distinct targets.
	reject("non-deterministic label", "denominator", &bad, full)
	bad = *r
	bad.Next = slices.Clone(r.Next)
	row := slices.Clone(r.Next[0])
	bad.Next[0] = row
	row[observe], row[authorize] = row[authorize], row[observe]
	reject("swapped targets", "wrong target", &bad, full)
	row[observe] = r.Next[0][observe]
	reject("redirected target", "wrong target", &bad, full)

	// These distinct labels stutter at initial(). Dropping one in favor of
	// the other preserves all counts of paths, steps and observed states.
	loop := func(event string) int {
		return slices.IndexFunc(paths, func(p []string) bool { return len(p) == 1 && p[0] == event })
	}
	a, b := loop("ReceiveReply"), loop("LoseReply")
	changed := slices.Clone(paths)
	changed[a] = paths[b]
	reject("missing self-loop", "missing 0/ReceiveReply", r, genSuite{changed, runs, true})
	changed[b] = paths[a]
	reject("unstable ordering", "non-deterministic", r, genSuite{changed, runs, true})
	changed[a] = []string{"Forged"}
	reject("extra label", "unknown event", r, genSuite{changed, runs, true})
	reject("extra path", "redundant paths", r, genSuite{append(paths, paths[a]), append(runs, runs[a]), true})

	limit := slices.IndexFunc(paths, func(p []string) bool { return len(p) == c.longest })
	reject("bounded suite", "bounded", r, genSuite{paths, runs, false})
	reject("false completion at depth limit", "missing", r, genSuite{paths[:limit], runs[:limit], true})
	reject("missing replay", "incomplete replay", r, genSuite{paths, runs[1:], true})
	observed := slices.Clone(runs)
	observed[limit] = runs[limit][:c.longest]
	reject("missing final observation", "observations", r, genSuite{paths, observed, true})
	observed[limit] = slices.Clone(runs[limit])
	observed[limit][0].Valid = !observed[limit][0].Valid
	reject("wrong reset", "initial state", r, genSuite{paths, observed, true})
	observed[limit][0] = runs[limit][0]
	observed[limit][1].Valid = !observed[limit][1].Valid
	reject("different intermediate state with same end", "prefix 1: wrong target", r, genSuite{paths, observed, true})
}
