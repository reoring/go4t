//go:build conformancepoc

package finalizer_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	poc "github.com/reoring/go4t/cmd/go4t/testdata/conformance"
	c "github.com/reoring/go4t/verify/conformance"
)

// Capabilities of confAdapter, not extra observations of the implementation.
// Restart reopens only the Store. The wire, async seam and informer survive.
type abstractionCaps struct {
	queued, pending bool // one Apply in transit; one accepted async Close
	cache           bool // release snapshot still usable for the same-RV UID race
}

// The reference decision is checked separately. An unavailable input is not
// a self-loop. In particular late-delivery requires a closed-fence rejection,
// and the asynchronous seam overlays only an Absent Store receipt.
func (a abstractionCaps) take(s poc.State, cmd string) (abstractionCaps, bool) {
	switch cmd {
	case "protect", "close", "lost-close", "restart":
		return a, true
	case "authorize": // one fixed grant; identical live retries are supported
		return a, s.Receipt == "Absent" || s.Receipt == "Granted" || s.Receipt == "Applied"
	case "apply", "lost-apply", "queue-apply":
		free := !a.queued
		a.queued = cmd == "queue-apply"
		return a, free
	case "late-delivery":
		ok := a.queued && s.Receipt == "Closed"
		a.queued = false
		return a, ok
	case "stable":
		return a, s.Owner == "Protected" && s.Valid && s.Database && s.Receipt == "Applied"
	case "lose-db":
		return a, s.Database
	case "edit":
		// A post-release edit would be reverted by copying the old image;
		// after replacement it would make *both* UID and RV stale.
		a.cache = false
		return a, s.Valid
	case "delete":
		return a, s.Owner == "Protected"
	case "async-close":
		a.pending = true
		return a, s.Receipt == "Absent"
	case "closing":
		return a, a.pending
	case "finish":
		ok := a.pending
		a.pending = false
		return a, ok
	case "read-error":
		return a, s.Owner == "Deleting" // ReadFailed instruments that provider read only
	case "release":
		a.cache = true
		return a, true
	case "released":
		return a, s.Owner == "Released"
	case "replace": // synthetic replacement also installs a fresh database
		return a, s.Owner == "Released" && a.cache && s.Database
	case "stale-uid":
		return a, s.Owner == "Replacement" && a.cache
	case "stale-rv":
		return a, s.Valid // EditSpec must actually invalidate the observed version
	default:
		panic("undeclared fixture capability: " + cmd)
	}
}

type abstractionPoint struct {
	row int
	cap abstractionCaps
}

type abstractionDetail struct{ from, event int }

type abstractionEdge struct {
	to     int
	detail []abstractionDetail // ordered original edges, never just the class representative's
	marks  []c.Mark
	budget int
}

type abstractionNode struct {
	point  abstractionPoint
	label  c.Fields
	access []string
	edges  map[string]abstractionEdge
}

type abstractionGraph []abstractionNode

func abstractionProduct(t *testing.T, r *poc.Reference, s *c.Suite, commands []string) abstractionGraph {
	// Join the two compiled views by BFS row only after checking the entire
	// alphabet and transition table. Projections alone are not unique IDs.
	if !slices.Equal(s.Alphabet, r.Events) || len(s.Rows) != len(r.States) {
		t.Fatal("reference and pinned suite have different domains")
	}
	for i, row := range s.Rows {
		if len(row.Edges) != len(r.Events) {
			t.Fatalf("incomplete Finalizer row %d", i)
		}
		for j, edge := range row.Edges {
			if edge.Event != j || edge.To != r.Next[i][j] {
				t.Fatalf("different reference edge %d/%s", i, r.Events[j])
			}
		}
	}
	words := make(map[string][]int, len(commands))
	for _, cmd := range commands {
		for _, name := range strings.Fields(confSteps[cmd].events) {
			event := slices.Index(r.Events, name)
			if event < 0 {
				t.Fatalf("%s: unknown event %s", cmd, name)
			}
			words[cmd] = append(words[cmd], event)
		}
	}
	var g abstractionGraph
	ids := make(map[abstractionPoint]int)
	add := func(p abstractionPoint, path []string) {
		ids[p] = len(g)
		g = append(g, abstractionNode{p, s.Rows[p.row].State, path, make(map[string]abstractionEdge)})
	}
	add(abstractionPoint{}, nil)
	for i := 0; i < len(g); i++ {
		n := g[i]
		from := n.point.row
		pre := r.States[from]
		if pre.Applying != n.point.cap.queued || (pre.Receipt == "Closing") != n.point.cap.pending || pre.Closing || pre.Reply || pre.Plan != "Noop" {
			t.Fatalf("%v: not a fixture checkpoint: %+v / %+v", n.access, pre, n.point.cap)
		}
		for _, cmd := range commands {
			capability, ok := n.point.cap.take(pre, cmd)
			word := words[cmd]
			plan := confSteps[cmd].plan
			if !ok || plan != "" && r.States[r.Next[from][word[0]]].Plan != plan {
				continue
			}
			edge := abstractionEdge{detail: make([]abstractionDetail, len(word))}
			at := from
			for k, event := range word {
				edge.detail[k] = abstractionDetail{at, event}
				edge.marks = append(edge.marks, s.Rows[at].Edges[event].Marks...)
				at = r.Next[at][event]
			}
			want := confExpected(cmd, pre, r.States[at])
			edge.marks = append(edge.marks, confEvidence(want)...)
			edge.budget = want.api + want.provider
			p := abstractionPoint{at, capability}
			if _, known := ids[p]; !known {
				add(p, slices.Concat(n.access, []string{cmd}))
			}
			edge.to = ids[p]
			n.edges[cmd] = edge
		}
	}
	return g
}

// Class IDs are indices of first representatives. Compare the empty word,
// command domains (including missing slots), ordered marks including wire
// results, cost ceilings and successor classes. Never compare access paths,
// capability bits, raw row identities or intermediate states as observations.
func (g abstractionGraph) minimize() []int {
	class := make([]int, len(g))
	for {
		var reps []int
		next := make([]int, len(g))
		for i, n := range g {
			next[i] = i
			for _, j := range reps {
				if maps.Equal(n.label, g[j].label) && maps.EqualFunc(n.edges, g[j].edges, func(a, b abstractionEdge) bool {
					return a.budget == b.budget && slices.Equal(a.marks, b.marks) && class[a.to] == class[b.to]
				}) {
					next[i] = j
					break
				}
			}
			if next[i] == i {
				reps = append(reps, i)
			}
		}
		if slices.Equal(class, next) {
			return next
		}
		class = next
	}
}
