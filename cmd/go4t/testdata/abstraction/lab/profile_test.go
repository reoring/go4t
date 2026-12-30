package lab

import (
	"slices"
	"testing"

	f "go4trun/finalizer"
)

var profileContracts = [...]struct {
	name string
	mask Profile
}{
	{"Safety", Safety}, {"Observation", Observation}, {"Effects", Effects},
	{"Safety|Effects", Safety | Effects}, {"Temporal", Temporal},
	{"Full", Full}, {"Full|Reply", Full | Reply},
}

type profileRun struct {
	src   Source
	class []int
	size  int
}

func experimentC(t *testing.T, minimize Minimize) {
	var runs [len(profileContracts)]profileRun
	var states []f.State
	var base Graph
	var columns []string
	for i, c := range profileContracts {
		s, values := finalizer(c.mask)
		g := s.Graph()
		if i == 0 {
			states, base = values, g
		}
		if !slices.Equal(states, values) || !slices.Equal(base.Events, g.Events) {
			t.Fatalf("%s changed the concrete states or alphabet", c.name)
		}
		labels := make(map[Label]bool)
		edges := 0
		for a, l := range g.Labels {
			labels[l] = true
			for e, edge := range g.Edges[a] {
				if edge.To < 0 || edge.To != base.Edges[a][e].To {
					t.Fatalf("%s changed concrete edge %d/%s", c.name, a, g.Events[e])
				}
				edges++
			}
		}
		if len(states) != 748 || edges != 11220 {
			t.Fatalf("%s: %d concrete states, %d edges", c.name, len(states), edges)
		}

		p := minimize(g)
		n := len(p.Q.Labels)
		runs[i] = profileRun{s, p.Class, n}
		columns = append(columns, c.name)
		// Contracts are ordered weak before strong. A stronger class must
		// have exactly one parent in every weaker comparable partition.
		delta := make(map[string]int)
		for j, weak := range profileContracts[:i] {
			if weak.mask&c.mask != weak.mask {
				continue
			}
			parent := make(map[int]int, n)
			for a, id := range p.Class {
				old := runs[j].class[a]
				if prev, ok := parent[id]; ok && prev != old {
					t.Fatalf("%s class %d merges %s classes %d and %d", c.name, id, weak.name, prev, old)
				}
				parent[id] = old
			}
			delta[weak.name] = n - runs[j].size
		}
		// Every input is allowed here, including unsuccessful attempts.
		t.Logf("C %s: concrete=%d/%d labels=%d initial=%+v classes=%d edges=%d strict rounds=%d added classes=%v",
			c.name, len(states), edges, len(labels), g.Labels[0], n, n*len(g.Events), p.Rounds, delta)
	}
	t.Logf("C reachable unordered pairs; split columns=%v", columns)
	profileFields(t, states, runs[:])
}

var profileNames = [...]string{"owner", "database", "valid", "receipt", "plan", "stale", "applying", "closing", "reply"}

func profileDiff(a, b f.State) int {
	mask := 0
	for i, differs := range [...]bool{
		a.Owner != b.Owner, a.Database != b.Database, a.Valid != b.Valid,
		a.Receipt != b.Receipt, a.Plan != b.Plan, a.Stale != b.Stale,
		a.Applying != b.Applying, a.Closing != b.Closing, a.Reply != b.Reply,
	} {
		if differs {
			mask |= 1 << i
		}
	}
	return mask
}

type profilePairs struct {
	n, a, b int // count and first concrete example
	split   [len(profileContracts)]int
}

func (p *profilePairs) add(a, b int, runs []profileRun) {
	if p.n == 0 {
		p.a, p.b = a, b
	}
	p.n++
	for i := range runs {
		if runs[i].class[a] != runs[i].class[b] {
			p.split[i]++
		}
	}
}

func (p *profilePairs) report(t *testing.T, field string) {
	if p.n == 0 {
		t.Logf("C %s: no comparable reachable pairs", field)
		return
	}
	t.Logf("C %s: comparable=%d split=%v", field, p.n, p.split)
}

func profileFields(t *testing.T, states []f.State, runs []profileRun) {
	var pairs [1 << len(profileNames)]profilePairs
	stale := make(map[string]*profilePairs)
	var plans []string
	for b, y := range states {
		plan := y.Plan.String()
		if stale[plan] == nil {
			stale[plan] = new(profilePairs) // include plans with no stale-only pair
			plans = append(plans, plan)
		}
		for a, x := range states[:b] {
			d := profileDiff(x, y)
			pairs[d].add(a, b, runs)
			if x.Stale != y.Stale && d&(d-1) == 0 {
				stale[plan].add(a, b, runs)
			}
		}
	}
	for i, name := range profileNames {
		pairs[1<<i].report(t, name)
	}
	for _, plan := range plans {
		stale[plan].report(t, "stale/"+plan)
	}
	reply := &pairs[1<<slices.Index(profileNames[:], "reply")]
	release := stale["Release"]
	if reply.n == 0 || release == nil || release.n == 0 {
		t.Fatal("missing reachable reply or stale Release contrast")
	}
	for i, c := range profileContracts {
		profileSufficient(t, pairs[:], i)
		if c.mask&Reply == 0 && reply.split[i] != 0 || c.mask&Reply != 0 && reply.split[i] != reply.n {
			t.Fatalf("%s: unexpected reply distinctions", c.name)
		}
		for _, plan := range plans {
			p := stale[plan]
			want := 0
			if plan == "Release" && c.mask != Safety {
				want = p.n
			}
			if p.split[i] != want {
				t.Fatalf("%s: unexpected stale distinctions for %s", c.name, plan)
			}
		}
		switch c.mask {
		case Observation, Effects, Temporal:
			profileReplay(t, c.name+" stale/Release", runs[i].src, release, f.EventSubmit, f.EventObserve)
		case Full | Reply:
			profileReplay(t, c.name+" reply", runs[i].src, reply)
		}
	}
}

// A retained set suffices iff it intersects every separated pair's difference
// mask. Numeric order visits all proper subsets before their supersets.
func profileSufficient(t *testing.T, pairs []profilePairs, i int) {
	var minimal []int
	var sets [][]string
	n := 0
candidate:
	for keep := range pairs {
		for d := range pairs {
			if keep&d == 0 && pairs[d].split[i] != 0 {
				continue candidate
			}
		}
		n++
		for _, m := range minimal {
			if keep&m == m {
				continue candidate
			}
		}
		minimal = append(minimal, keep)
		var fields []string
		for bit, name := range profileNames {
			if keep&(1<<bit) != 0 {
				fields = append(fields, name)
			}
		}
		sets = append(sets, fields)
	}
	t.Logf("C %s: sufficient on reachables=%d/%d inclusion-minimal=%v", profileContracts[i].name, n, len(pairs), sets)
}

// Replay from the two reachable states, not quotient representatives. Stop at
// the first observable difference, never using different target IDs as evidence.
func profileReplay(t *testing.T, name string, s Source, p *profilePairs, word ...f.Event) {
	a, b := p.a, p.b
	for k := 0; ; k++ {
		if x, y := s.Label(a), s.Label(b); x != y {
			t.Logf("C %s pair=(%d,%d) suffix=%v labels %+v vs %+v", name, p.a, p.b, word[:k], x, y)
			return
		}
		if k == len(word) {
			t.Fatalf("%s: pair (%d,%d) not distinguished by %v", name, p.a, p.b, word)
		}
		e := slices.Index(finalEvents, word[k])
		x, y := s.Step(a, e), s.Step(b, e)
		if x.Output != y.Output || x.Taken != y.Taken {
			t.Logf("C %s pair=(%d,%d) suffix=%v (output,taken)=(%q,%t) vs (%q,%t)", name, p.a, p.b, word[:k+1], x.Output, x.Taken, y.Output, y.Taken)
			return
		}
		a, b = x.To, y.To
	}
}
