package lab

import (
	"fmt"
	"slices"
	"testing"

	f "go4trun/finalizer"
)

type compositionPart struct {
	mask   Profile
	states []f.State
	src    Source
	p      Partition
	tests  []Predicate
}

// Compare concrete destinations, not just their images: a changed transition
// might stay within one component's class but cross another's boundary.
func (x compositionPart) compatible(base Source, states []f.State) error {
	if x.src.States != base.States || !slices.Equal(x.states, states) {
		return fmt.Errorf("different detail domain, order or initial state")
	}
	if !slices.Equal(x.src.Events, base.Events) {
		return fmt.Errorf("different event alphabet or order")
	}
	for i := range states {
		for e, name := range base.Events {
			if x.src.Step(i, e).To != base.Step(i, e).To { // includes refusal (-1)
				return fmt.Errorf("different concrete transition at %d/%s", i, name)
			}
		}
	}
	if err := checkExact(x.src, x.p); err != nil {
		return err
	}
	return checkBasis(x.p.Q, x.tests)
}

// Append one disjoint contract. Intern only tuples witnessed by a common
// detail, then compute each row from the two quotient rows, not the model.
func compositionAdd(left Partition, right compositionPart) (Partition, error) {
	ids := make(map[[2]int]int)
	class := make([]int, len(left.Class))
	for i, a := range left.Class {
		class[i] = partitionID(ids, [2]int{a, right.p.Class[i]})
	}
	q := Graph{Events: left.Q.Events, Labels: make([]Label, 0, len(ids)), Edges: make([][]Edge, 0, len(ids))}
	for i, id := range class {
		if id != len(q.Labels) {
			continue
		}
		a, b := left.Class[i], right.p.Class[i]
		l, r := left.Q.Labels[a], right.p.Q.Labels[b]
		switch right.mask {
		case Safety:
			l.Safe = r.Safe
		case Observation:
			l.Observation = r.Observation
		case Temporal:
			l.Trigger, l.Goal, l.Enabled = r.Trigger, r.Goal, r.Enabled
		}
		row := make([]Edge, len(q.Events))
		for e, x := range left.Q.Edges[a] {
			y := right.p.Q.Edges[b][e]
			if (x.To < 0) != (y.To < 0) {
				return Partition{}, fmt.Errorf("inconsistent allowedness at %d/%s", id, q.Events[e])
			}
			if x.To >= 0 {
				to, ok := ids[[2]int{x.To, y.To}]
				if !ok {
					return Partition{}, fmt.Errorf("unrealized successor at %d/%s", id, q.Events[e])
				}
				x.To = to
			}
			if right.mask == Effects {
				x.Output = y.Output
			}
			if right.mask == Temporal {
				x.Taken = y.Taken
			}
			row[e] = x
		}
		q.Labels = append(q.Labels, l)
		q.Edges = append(q.Edges, row)
	}
	return Partition{Class: class, Q: q}, nil
}

// Keep the joined successors for Pre, but evaluate each original DAG in its
// own observation vocabulary. No component class map enters the evaluator.
func compositionLift(q Graph, parts []compositionPart) error {
	n := len(q.Labels)
	view := Graph{Events: q.Events, Labels: make([]Label, n), Edges: make([][]Edge, n)}
	for i := range view.Edges {
		view.Edges[i] = make([]Edge, len(q.Events))
	}
	var columns [][]bool
	for _, part := range parts {
		for i, l := range q.Labels {
			if part.mask != Safety {
				l.Safe = false
			}
			if part.mask != Observation {
				l.Observation = ""
			}
			if part.mask != Temporal {
				l.Trigger, l.Goal, l.Enabled = false, false, 0
			}
			view.Labels[i] = l
			for e, x := range q.Edges[i] {
				if part.mask != Effects {
					x.Output = ""
				}
				if part.mask != Temporal {
					x.Taken = false
				}
				view.Edges[i][e] = x
			}
		}
		start := len(columns)
		for k, test := range part.tests {
			if err := checkNode(test, k, len(q.Events)); err != nil {
				return err
			}
			col := make([]bool, n)
			predicateColumn(view, test, columns[start:], col)
			columns = append(columns, col)
		}
	}
	seen := make(map[string]int, n)
	vector := make([]byte, (len(columns)+7)/8)
	for i := range q.Labels {
		clear(vector)
		for k, col := range columns {
			if col[i] {
				vector[k/8] |= 1 << (k % 8)
			}
		}
		key := string(vector)
		if j, ok := seen[key]; ok {
			return fmt.Errorf("identical lifted vectors for %d and %d", j, i)
		}
		seen[key] = i
	}
	return nil
}

func TestComposition(t *testing.T) {
	base, states := finalizer(0)
	var parts []compositionPart
	for _, mask := range []Profile{Safety, Observation, Effects, Temporal} {
		s, values := finalizer(mask)
		p := refine(s.Graph())
		x := compositionPart{mask, values, s, p, basis(p.Q)}
		if err := x.compatible(base, states); err != nil {
			t.Fatalf("H component %d: %v", mask, err)
		}
		parts = append(parts, x)
		t.Logf("H component mask=%d classes=%d nodes=%d", mask, len(p.Q.Labels), len(x.tests))
	}

	// Reuse the previous quotient and all its component DAGs at each step.
	// The direct Full refinement is an oracle only, never a join input.
	full, _ := finalizer(Full)
	direct := refine(full.Graph())
	if len(direct.Q.Labels) != 260 {
		t.Fatalf("H direct Full: %d classes", len(direct.Q.Labels))
	}
	for _, part := range parts {
		if part.mask == Temporal {
			compositionControls(t, base, states, part, direct.Q)
		}
	}
	for _, order := range []string{"forward", "reverse"} {
		if order == "reverse" {
			slices.Reverse(parts)
		}
		p, mask := parts[0].p, parts[0].mask
		product, nodes := len(p.Q.Labels), len(parts[0].tests)
		for i, x := range parts[1:] {
			pairs := len(p.Q.Labels) * len(x.p.Q.Labels)
			product *= len(x.p.Q.Labels)
			nodes += len(x.tests)
			mask |= x.mask
			var err error
			p, err = compositionAdd(p, x)
			if err != nil {
				t.Fatal(err)
			}
			fresh, values := finalizer(mask)
			if !slices.Equal(states, values) {
				t.Fatalf("H mask=%d changed detail order", mask)
			}
			if err := checkExact(fresh, p); err != nil {
				t.Fatalf("H mask=%d correspondence: %v", mask, err)
			}
			if err := checkPairs(p.Q); err != nil {
				t.Fatalf("H mask=%d pairs: %v", mask, err)
			}
			if err := compositionLift(p.Q, parts[:i+2]); err != nil {
				t.Fatalf("H mask=%d certificate: %v", mask, err)
			}
			n := len(p.Q.Labels)
			t.Logf("H %s mask=%d mappings=%d concrete edges=%d realized=%d step product=%d raw product=%d joined edges=%d lifted nodes=%d distinct vectors=%d pairs=%d",
				order, mask, len(p.Class), len(p.Class)*len(p.Q.Events), n, pairs, product, n*len(p.Q.Events), nodes, n, n*(n-1)/2)
		}
		if mask != Full || !slices.Equal(p.Class, direct.Class) || !slices.Equal(p.Q.Events, direct.Q.Events) ||
			!slices.Equal(p.Q.Labels, direct.Q.Labels) || !slices.EqualFunc(p.Q.Edges, direct.Q.Edges, slices.Equal[[]Edge]) {
			t.Fatalf("H %s differs from direct Full in canonical mapping or behavior", order)
		}
		t.Logf("H %s = direct Full (%d strict rounds); no union refinement or new certificate nodes during joins", order, direct.Rounds)
	}
}

func compositionControls(t *testing.T, base Source, states []f.State, x compositionPart, q Graph) {
	var rejected []string
	reject := func(name string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("H accepted %s", name)
		}
		rejected = append(rejected, name)
	}
	bad := x
	bad.states = slices.Clone(x.states)
	bad.states[0], bad.states[1] = bad.states[1], bad.states[0]
	reject("initial", bad.compatible(base, states))
	bad.states[0], bad.states[1], bad.states[2] = bad.states[1], bad.states[2], bad.states[0]
	reject("detail-order", bad.compatible(base, states))
	bad = x
	bad.src.Events = x.src.Events[1:]
	reject("alphabet", bad.compatible(base, states))
	bad = x
	bad.src.Step = func(int, int) Edge { return Edge{To: -1} }
	reject("refusal", bad.compatible(base, states))

	// Redirect one self-loop within its old class. Reachability and the
	// component certificate survive, but this is not the same transition.
	bad = x
redirect:
	for i, k := range x.p.Class {
		other := slices.Index(x.p.Class, k)
		if other == i {
			continue
		}
		for e := range x.src.Events {
			if x.src.Step(i, e).To == i {
				bad.src.Step = func(j, event int) Edge {
					edge := x.src.Step(j, event)
					if j == i && event == e {
						edge.To = other
					}
					return edge
				}
				break redirect
			}
		}
	}
	if err := checkExact(bad.src, bad.p); err != nil {
		t.Fatalf("H redirect should be invisible locally: %v", err)
	}
	reject("within-class redirect", bad.compatible(base, states))
	bad = x
	bad.p.Q.Labels = slices.Clone(x.p.Q.Labels)
	bad.p.Q.Labels[0].Trigger = !bad.p.Q.Labels[0].Trigger
	reject("stale quotient", bad.compatible(base, states))
	bad = x
	bad.tests = bad.tests[:len(bad.tests)-1]
	reject("missing separator", bad.compatible(base, states))
	reject("incomplete lift", compositionLift(q, []compositionPart{x}))
	t.Logf("H rejected %d controls: %v", len(rejected), rejected)
}
