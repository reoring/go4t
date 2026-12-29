// Experiments for ADR 0050 only. No CLI verdict is produced here.
package temporal

import (
	"fmt"
	"math/bits"
	"slices"
)

// A state number denotes a complete concrete state, not an abstraction or
// hash. Edges list allowed transitions only. Event labels are deterministic
// at a state. Taken is a set of action IDs, not a state change flag.
type edge struct {
	Event string
	To    int
	Taken uint64
}

type node struct {
	Trigger, Goal bool
	Enabled       uint64
	Edges         []edge
}

type graph []node // initial state = 0

const stutter = "@terminal"

type fairness struct{ Weak, Strong uint64 }

type lasso struct {
	Prefix, Loop []string
	PendingFrom  int // state index in the prefix, 0 through len(Prefix)
}

// A graph with no reachable trigger is not an eligible synthesis input.
// Each query must return a concrete counterexample or nil for full closure.
type oracle func(fairness) *lasso

type solution struct {
	Fair       fairness
	Weakened   map[int]lasso // one-step weakenings by zero-based action ID
	Impossible *lasso        // fair even at maximum strength, if non-nil
	Queries    int
}

func bit(i int) uint64 { return uint64(1) << i }

// In this experiment enabledness is exact: the action can be taken on some
// allowed outgoing edge. Add stuttering only to real terminal states, never
// to a vertex that loses its last edge when restricting to !Goal.
func prepare(g graph) error {
	if len(g) == 0 {
		return fmt.Errorf("no initial state")
	}
	for i, n := range g {
		var possible uint64
		seen := make(map[string]bool, len(n.Edges))
		for _, e := range n.Edges {
			if e.To < 0 || e.To >= len(g) || e.Event == "" || e.Event == stutter || seen[e.Event] {
				return fmt.Errorf("invalid edge at state %d: %+v", i, e)
			}
			seen[e.Event] = true
			possible |= e.Taken
		}
		if diff := possible ^ n.Enabled; diff != 0 {
			return fmt.Errorf("inconsistent enabledness at state %d, action %d", i, bits.TrailingZeros64(diff))
		}
	}
	for i := range g {
		if len(g[i].Edges) == 0 {
			g[i].Edges = []edge{{Event: stutter, To: i}}
		}
	}
	return nil
}

// The caller supplies the full graph and removes no edges. Mark precisely
// those vertices reachable from a pending trigger without visiting Goal.
// Store one valid prefix for any candidate fair loop's entry vertex.
type paths struct {
	Pending       []bool
	Trigger       bool
	parent, start []int
	via           []string
}

func pendingPaths(g graph) paths {
	n := len(g)
	p := paths{Pending: make([]bool, n), parent: make([]int, n), start: make([]int, n), via: make([]string, n)}
	for i := range g {
		p.parent[i] = -2
		p.start[i] = -1
	}
	p.parent[0] = -1
	queue := []int{0}
	var seeds []int
	for head := 0; head < len(queue); head++ {
		i := queue[head]
		if g[i].Trigger {
			p.Trigger = true
			if !g[i].Goal {
				seeds = append(seeds, i)
				p.Pending[i] = true
				p.start[i] = i
			}
		}
		for _, e := range g[i].Edges {
			if p.parent[e.To] == -2 {
				p.parent[e.To] = i
				p.via[e.To] = e.Event
				queue = append(queue, e.To)
			}
		}
	}
	// A pending suffix can reenter a state on the path to its trigger, so
	// never overwrite the ordinary BFS parent links when extending it.
	p.parent = append(p.parent, make([]int, n)...)
	p.via = append(p.via, make([]string, n)...)
	for head := 0; head < len(seeds); head++ {
		i := seeds[head]
		for _, e := range g[i].Edges {
			if p.Pending[e.To] || g[e.To].Goal {
				continue
			}
			p.Pending[e.To] = true
			p.start[e.To] = p.start[i]
			p.parent[n+e.To] = i
			p.via[n+e.To] = e.Event
			seeds = append(seeds, e.To)
		}
	}
	return p
}

func (p paths) witness(at int, loop []string) *lasso {
	var rev []string
	n := len(p.Pending)
	for at != p.start[at] {
		rev = append(rev, p.via[n+at])
		at = p.parent[n+at]
	}
	tail := len(rev)
	for p.parent[at] >= 0 {
		rev = append(rev, p.via[at])
		at = p.parent[at]
	}
	slices.Reverse(rev)
	return &lasso{Prefix: rev, Loop: loop, PendingFrom: len(rev) - tail}
}
