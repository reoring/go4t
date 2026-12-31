package mutation

import (
	"slices"
	"strconv"

	"github.com/reoring/go4t/explore"
	"github.com/reoring/go4t/verify"
)

// Keep the first-infection path used by ordinary analysis. With guidance,
// a difference hidden by Read is feedback to expand that pair as well as
// the remaining common prefixes. The first differing read stops the same
// BFS; it may follow a different activation of the site.
func (m Paired[S, E]) search(start pair[S], guide bool, limits verify.Limits) ([]target[S], verify.Report) {
	type link struct {
		from  S
		event E
	}
	var incoming link
	var parents map[S]link
	var control, direct, last pair[S]
	var hidden target[S]
	// Search formats its witness with fmt.Sprint. Compact indices avoid
	// copying a long constructor name at every step before the byte check.
	slots := make([]int, len(m.Alphabet))
	for i := range slots {
		slots[i] = i
	}
	step := func(p pair[S], slot int) pair[S] {
		e := m.Alphabet[slot]
		if p.a != p.b && e == m.Site {
			return p // a second edit would confound attribution
		}
		var next pair[S]
		next.a, next.b = m.Step(p.a, p.b, e)
		if p.a != p.b && next.a == next.b {
			return p // once masked, this occurrence cannot explain a later split
		}
		if p == start {
			if e == m.Alphabet[0] {
				control = next
			}
			if e == m.Site {
				direct = next
			}
		}
		incoming = link{p.a, e}
		return next
	}
	observe := func(p pair[S]) bool {
		if p.a == p.b {
			// Search commits states only on first discovery. Retain just the
			// common predecessors needed to explain the first hidden split.
			if guide && hidden.events == nil && p != start {
				if parents == nil {
					parents = make(map[S]link)
				}
				parents[p.a] = incoming
			}
			return true
		}
		if !guide || m.Read(p.a) != m.Read(p.b) {
			last = p
			return false
		}
		if hidden.events == nil {
			path := []string{incoming.event.String()}
			for s := incoming.from; s != start.a; {
				via := parents[s]
				path = append(path, via.event.String())
				s = via.from
			}
			slices.Reverse(path)
			hidden = target[S]{path, NotObserved, p}
			parents = nil
		}
		return true
	}
	r := explore.Search(start, slots, step, observe, limits)
	if r.Verdict != verify.Counterexample && r.Verdict != verify.Exhaustive {
		return nil, r
	}
	var paths []target[S]
	if guide && m.Alphabet[0] != m.Site {
		paths = append(paths, target[S]{[]string{m.Alphabet[0].String()}, NotReached, control})
	}
	if direct.a == direct.b && (guide || r.Verdict == verify.Exhaustive) {
		paths = append(paths, target[S]{[]string{m.Site.String()}, NotInfected, direct})
	}
	if hidden.events != nil {
		paths = append(paths, hidden)
	}
	if r.Verdict == verify.Counterexample {
		for i, text := range r.Events {
			slot, _ := strconv.Atoi(text) // only the integers supplied above
			r.Events[i] = m.Alphabet[slot].String()
		}
		want := MissingProperty
		if !guide && m.Read(last.a) == m.Read(last.b) {
			want = NotObserved
		}
		paths = append(paths, target[S]{r.Events, want, last})
	}
	return paths, r
}
