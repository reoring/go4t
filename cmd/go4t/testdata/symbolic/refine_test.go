package symbolic

import (
	"slices"
	"testing"

	"github.com/reoring/go4t/ast"
)

// The low bits identify the old block even after appending another split.
// Only live blocks need splitting. Keep Bad visible in every view.
type refBlock struct {
	base string
	bits uint
}

type refEdge struct {
	from  refBlock
	event string
	to    refBlock
}

type refGraph struct {
	start       refBlock
	rows        map[refBlock][]refEdge
	support     map[refEdge][]refState
	independent bool
}

func (m *refModel) block(s refState, view []refPredicate) refBlock {
	if m.holds(m.bad, s) {
		return refBlock{base: "Bad"}
	}
	b := refBlock{base: "Live"}
	if m.file != deliveryFile {
		if s[4].(bool) {
			return refBlock{base: "Delivered"}
		}
		if !s[2].(bool) || s[3].(bool) {
			return refBlock{base: "Clear"}
		}
		b.base = "Open"
	}
	for i, p := range view {
		if m.holds(p.x, s) {
			b.bits |= 1 << i
		}
	}
	return b
}

func (m *refModel) graph(view []refPredicate, independent bool) refGraph {
	g := refGraph{m.block(m.initial, view), make(map[refBlock][]refEdge), make(map[refEdge][]refState), independent}
	// Remember all local witnesses, including members unreachable from start.
	// The independent variant forgets the correlation of the post's generations
	// with its control flags. Such extra edges need not have any witness.
	for _, e := range m.events {
		posts := make(map[refBlock][]refState)
		for _, s := range m.basis {
			from := m.block(s, view)
			n := m.next(s, e)
			a := refEdge{from, e, m.block(n, view)}
			if _, ok := g.support[a]; !ok {
				g.rows[from] = append(g.rows[from], a)
			}
			g.support[a] = append(g.support[a], s)
			if independent && from.base == "Open" {
				posts[from] = append(posts[from], n)
			}
		}
		for from, row := range posts {
			for _, flags := range row {
				for _, pair := range row {
					flags[0], flags[1] = pair[0], pair[1]
					a := refEdge{from, e, m.block(flags, view)}
					if _, ok := g.support[a]; !ok {
						g.rows[from] = append(g.rows[from], a)
						g.support[a] = nil
					}
				}
			}
		}
	}
	return g
}

func (g refGraph) search() (int, []refEdge) {
	queue := []refBlock{g.start}
	paths := map[refBlock][]refEdge{g.start: {}}
	// len(queue) grows as new blocks are discovered.
	for i := 0; i < len(queue); i++ {
		s := queue[i]
		for _, a := range g.rows[s] {
			if _, ok := paths[a.to]; !ok {
				paths[a.to] = append(slices.Clip(paths[s]), a)
				queue = append(queue, a.to)
			}
		}
	}
	return len(queue), paths[refBlock{base: "Bad"}]
}

// Progress means no lifting of this particular abstract STATE sequence,
// not that the event word became impossible. Track all nondeterministic lifts.
func (g refGraph) survives(path []refEdge, oldBits int) bool {
	old := func(b refBlock) refBlock { b.bits &= (1 << oldBits) - 1; return b }
	frontier := map[refBlock]bool{g.start: true}
	for _, a := range path {
		next := map[refBlock]bool{}
		for s := range frontier {
			for _, b := range g.rows[s] {
				if b.event == a.event && old(s) == a.from && old(b.to) == a.to {
					next[b.to] = true
				}
			}
		}
		frontier = next
	}
	return len(frontier) != 0
}

type refReplay struct {
	mismatch int
	prefix   refState
	word     []string
	unsafe   bool
}

func (m *refModel) replay(view []refPredicate, path []refEdge) refReplay {
	s := m.initial
	r := refReplay{mismatch: -1, unsafe: m.holds(m.bad, s)}
	for i, a := range path {
		if r.unsafe {
			break
		}
		n := m.next(s, a.event)
		r.word = append(r.word, a.event)
		if r.mismatch < 0 && m.block(n, view) != a.to {
			r.mismatch, r.prefix = i, s
		}
		// The mismatch diagnoses a path, not the input word. Keep replaying.
		s, r.unsafe = n, m.holds(m.bad, n)
	}
	return r
}

// The score counts the members retained with the real prefix. Reject even
// high scoring splits unless they separate *all* enabling states and block
// every lift. Prefer a source atom to a new expression on equal scores.
func (m *refModel) choose(t *testing.T, g refGraph, view []refPredicate, path []refEdge, r refReplay, pool []refPredicate) (refPredicate, bool) {
	a := path[r.mismatch]
	seen := map[string]bool{}
	for _, p := range view {
		seen[p.name] = true
	}
	var best refPredicate
	var proposals []string
	score, duplicates, rejected := 0, 0, 0
	for _, p := range pool {
		if seen[p.name] {
			duplicates++
			continue
		}
		seen[p.name] = true
		proposals = append(proposals, p.origin+":"+p.name)
		side := m.holds(p.x, r.prefix)
		if slices.ContainsFunc(g.support[a], func(s refState) bool { return m.holds(p.x, s) == side }) {
			rejected++
			continue
		}
		n := 0
		for _, s := range m.basis {
			if m.block(s, view) == a.from && m.holds(p.x, s) == side {
				n++
			}
		}
		if n <= score {
			continue
		}
		trial := m.graph(append(slices.Clip(view), p), g.independent)
		if trial.survives(path, len(view)) {
			rejected++
			continue
		}
		best, score = p, n
	}
	t.Logf("C feasible edge=%v support=%d incompatible prefix=%v candidates=%q duplicates=%d rejected=%d retained=%d selected=%q origin=%q", a, len(g.support[a]), r.prefix, proposals, duplicates, rejected, score, best.name, best.origin)
	return best, score > 0
}

type refResult struct {
	status string
	view   []refPredicate
	word   []string
	local  int
}

func (m *refModel) refine(t *testing.T, vocabulary string, budget int) refResult {
	independent := m.file == generationFile
	var result refResult
	for round := 0; ; round++ {
		v := result.view
		g := m.graph(v, independent)
		reached, path := g.search()
		r := m.replay(v, path)
		t.Logf("C %s faulty=%t vocabulary=%s round=%d independent=%t splits=%d reached=%d edges=%d path=%v replay=%v mismatch=%d unsafe=%t", m.file, m.faulty, vocabulary, round, independent, len(v), reached, len(g.support), path, r.word, r.mismatch, r.unsafe)
		switch {
		case r.unsafe:
			result.status, result.word = "COUNTEREXAMPLE", r.word
		case path == nil:
			result.status = "CLOSED" // candidate only, not a proof
		case r.mismatch < 0:
			t.Fatal("Bad without mismatch or unsafe replay")
		case round >= budget:
			result.status = "UNKNOWN: budget"
		case len(g.support[path[r.mismatch]]) == 0:
			if !independent || m.graph(v, false).survives(path, len(v)) {
				t.Fatal("relation refinement made no progress")
			}
			t.Logf("C locally infeasible %v; restore correlation, no state split", path[r.mismatch])
			independent = false
			result.local++
			continue
		default:
			pool := m.source
			switch vocabulary {
			case "fields":
				pool = slices.DeleteFunc(slices.Clone(pool), func(p refPredicate) bool {
					_, field := p.x.(*ast.Field)
					return !field
				})
			case "source":
			case "preimage":
				pool = append(slices.Clip(pool), m.preimages(t, m.bad, r.word[r.mismatch:]...)...)
			default:
				t.Fatalf("unknown vocabulary %q", vocabulary)
			}
			p, ok := m.choose(t, g, v, path, r, pool)
			if ok {
				result.view = append(v, p)
				continue
			}
			result.status = "UNKNOWN: no separating predicate"
		}
		t.Logf("C %s local refinements=%d splits=%d witness=%v", result.status, result.local, len(result.view), result.word)
		return result
	}
}
