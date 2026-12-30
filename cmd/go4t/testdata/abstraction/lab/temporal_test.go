package lab

import (
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

func temporalSource(g Graph) Source {
	return Source{
		Events: g.Events, States: len(g.Labels),
		Label: func(i int) Label { return g.Labels[i] },
		Step:  func(i, e int) Edge { return g.Edges[i][e] },
	}
}

// On the concrete side these callbacks go back to the emitted functions,
// including during replay. An allowed attempt need not earn action credit.
func temporalModel(s Source) temporal.Model[int] {
	return temporal.Model[int]{
		Names:   s.Events,
		Trigger: func(i int) bool { return s.Label(i).Trigger },
		Goal:    func(i int) bool { return s.Label(i).Goal },
		Enabled: func(i, e int) bool { return s.Label(i).Enabled&(1<<e) != 0 },
		Allowed: func(i, e int) bool { return s.Step(i, e).To >= 0 },
		Step:    func(i, e int) int { return s.Step(i, e).To },
		Taken:   func(i, e, _ int) bool { return s.Step(i, e).Taken },
	}
}

func temporalSearch(t *testing.T, s Source, opts temporal.Options) temporal.Result {
	t.Helper()
	r := temporal.Check(temporalModel(s), opts)
	if r.Checked != uint64(s.States) || r.Coverage == nil || !r.Coverage.FairExecution || !r.Coverage.Trigger || !r.Coverage.FairContinuation ||
		!(r.Verdict == verify.Exhaustive && r.Witness == nil || r.Verdict == verify.Counterexample && r.Witness != nil) {
		t.Fatalf("incomplete temporal comparison: %+v", r)
	}
	return r
}

// A whole quotient loop maps the entry fiber into itself. Among m+1
// boundaries two must agree, not necessarily the first and last. Move the
// transient copies into the prefix without moving the original trigger.
func temporalLift(t *testing.T, s Source, class []int, l temporal.Lasso, budget int) (temporal.Lasso, int, bool) {
	t.Helper()
	at := 0
	walk := func(word []string) {
		for _, name := range word {
			if name == temporal.Terminal {
				// Synthetic stutter; temporal replay requires a genuine deadlock.
				continue
			}
			e := slices.Index(s.Events, name)
			if e < 0 {
				t.Fatalf("unknown event %q", name)
			}
			next := s.Step(at, e).To
			if next < 0 {
				t.Fatalf("disallowed event %q at %d", name, at)
			}
			at = next
		}
	}
	walk(l.Prefix)
	entry, m := class[at], 0
	for _, c := range class {
		if c == entry {
			m++
		}
	}
	seen := map[int]int{at: 0}
	for j := 1; j <= min(m, budget); j++ {
		walk(l.Loop)
		if class[at] != entry {
			t.Fatalf("left entry fiber %d after %d loops", entry, j)
		}
		if i, ok := seen[at]; ok {
			extend := func(word []string, n int) []string {
				word = slices.Grow(slices.Clip(word), n*len(l.Loop))
				for range n {
					word = append(word, l.Loop...)
				}
				return word
			}
			l.Prefix = extend(l.Prefix, i)
			l.Loop = extend(l.Loop, j-i-1)
			return l, m, true
		}
		seen[at] = j
	}
	return temporal.Lasso{}, m, false
}

func temporalReplay(t *testing.T, s Source, class []int, opts temporal.Options, w *temporal.Witness) (temporal.Lasso, int) {
	t.Helper()
	l, m, ok := temporalLift(t, s, class, w.Lasso, s.States)
	if !ok || l.PendingFrom != w.PendingFrom {
		t.Fatalf("no lift preserving trigger within fiber %d: %+v", m, w)
	}
	opts.Replay = &l
	r := temporal.Check(temporalModel(s), opts)
	if r.Verdict != verify.Counterexample || r.Witness == nil || r.Witness.Kind != w.Kind || len(r.Witness.Analysis) != len(w.Analysis) {
		t.Fatalf("lift %+v from %+v failed replay: %+v", l, w, r)
	}
	for i, want := range w.Analysis {
		want.Taken *= len(l.Loop) / len(w.Loop)
		if got := r.Witness.Analysis[i]; got != want {
			t.Fatalf("loop credit changed: got %+v, want %+v", got, want)
		}
	}
	return l, m
}

var temporalActions = [...]string{"Observe", "Submit", "DeliverClose", "FinishClose"}

type temporalVector [len(temporalActions)]int

func (v temporalVector) options() temporal.Options {
	o := temporal.Options{Depth: -1, Candidates: temporalActions[:]}
	for i, strength := range v {
		switch strength {
		case 1:
			o.Fairness.Weak = append(o.Fairness.Weak, temporalActions[i])
		case 2:
			o.Fairness.Strong = append(o.Fairness.Strong, temporalActions[i])
		}
	}
	return o
}

func temporalMinima(good []temporalVector) []temporalVector {
	var minima []temporalVector
	for _, v := range good {
		if !slices.ContainsFunc(good, func(u temporalVector) bool {
			for i := range u {
				if u[i] > v[i] {
					return false
				}
			}
			return u != v
		}) {
			minima = append(minima, v)
		}
	}
	return minima
}

func experimentD(t *testing.T, minimize Minimize) {
	s, _ := finalizer(Temporal)
	// Only fairness changes across searches. Materialize the full graph
	// once; the lift and replay below still use fresh model callbacks.
	detail := s.Graph()
	concrete := temporalSource(detail)
	p := minimize(detail)
	q := temporalSource(p.Q)
	var original, reduced []temporalVector
	var lifted, extended, longer, maxFiber, maxLoops int
	for code := range 81 {
		var v temporalVector
		n := code
		for i := range v {
			v[i], n = n%3, n/3
		}
		opts := v.options()
		a, b := temporalSearch(t, concrete, opts), temporalSearch(t, q, opts)
		if a.Checked != 748 || a.Transitions != 11220 || b.Transitions != uint64(q.States*len(s.Events)) {
			t.Fatalf("unexpected finalizer coverage: concrete=%+v quotient=%+v", a, b)
		}
		if a.Verdict == verify.Exhaustive {
			original = append(original, v)
		}
		if b.Verdict == verify.Exhaustive {
			reduced = append(reduced, v)
			continue
		}
		w := b.Witness
		l, m := temporalReplay(t, s, p.Class, opts, w)
		lifted++
		if len(l.Prefix) > len(w.Prefix) {
			extended++
		}
		if len(l.Loop) > len(w.Loop) {
			longer++
		}
		maxFiber = max(maxFiber, m)
		maxLoops = max(maxLoops, (len(l.Prefix)-len(w.Prefix)+len(l.Loop))/len(w.Loop))
	}
	a, b := temporalMinima(original), temporalMinima(reduced)
	t.Logf("D: states=%d->%d edges=%d->%d sufficient/81=%d->%d minima %v (none=0 WF=1 SF=2)=%v->%v", s.States, q.States, s.States*len(s.Events), q.States*len(q.Events), len(original), len(reduced), temporalActions, a, b)
	t.Logf("D: concrete replays=%d prefix extensions=%d longer periods=%d max loops=%d max entry fiber=%d", lifted, extended, longer, maxLoops, maxFiber)
	declared := temporalVector{1, 2, 1, 1}
	if !slices.Equal(original, reduced) || !slices.Equal(a, b) || len(original) != 8 || len(a) != 1 || a[0] != declared {
		t.Fatalf("cleanup fairness changed: concrete=%v quotient=%v", original, reduced)
	}
	temporalCreditMutation(t, s, p, declared.options())
	temporalExamples(t, minimize)
}

// Over-crediting missed cleanup submissions can invent a fair violation.
// Changing just credit is inconsistent; changing enabledness too makes the
// graph locally consistent, but its witness must still fail original replay.
func temporalCreditMutation(t *testing.T, s Source, p Partition, opts temporal.Options) {
	t.Helper()
	q := temporalSource(p.Q)
	submit := slices.Index(q.Events, "Submit")
	bad := q
	bad.Step = func(i, e int) Edge {
		edge := q.Step(i, e)
		if e == submit && q.Label(i).Trigger {
			edge.Taken = true
		}
		return edge
	}
	if r := temporal.Check(temporalModel(bad), opts); r.Verdict != verify.Unsupported {
		t.Fatalf("inconsistent credit accepted: %+v", r)
	}
	bad.Label = func(i int) Label {
		l := q.Label(i)
		if l.Trigger {
			l.Enabled |= 1 << submit
		}
		return l
	}
	w := temporalSearch(t, bad, opts).Witness
	if w == nil {
		t.Fatal("expected spurious fair loop after crediting missed Submit")
	}
	l, _, ok := temporalLift(t, s, p.Class, w.Lasso, s.States)
	if !ok {
		t.Fatal("credit mutation unexpectedly changed concrete closure")
	}
	opts.Replay = &l
	if r := temporal.Check(temporalModel(s), opts); r.Verdict != verify.Tested {
		t.Fatalf("invented Submit credit survived replay: %+v", r)
	}
	t.Logf("D: rejected inconsistent Submit credit and spurious fair loop %+v", l)
}

func temporalExamples(t *testing.T, minimize Minimize) {
	t.Helper()
	// The trigger at 1 is fleeting. The indistinguishable tail follows
	// 2 -> 3 -> 4 -> 3; one abstract tick cannot close the concrete walk.
	g := Graph{
		Events: []string{"tick"},
		Labels: []Label{{}, {Trigger: true}, {Enabled: 1}, {Enabled: 1}, {Enabled: 1}},
		Edges:  [][]Edge{{{To: 1}}, {{To: 2}}, {{To: 3, Taken: true}}, {{To: 4, Taken: true}}, {{To: 3, Taken: true}}},
	}
	opts := temporal.Options{Depth: -1, Fairness: temporal.Fairness{Strong: g.Events}}
	s, p := temporalSource(g), minimize(g)
	w := temporalSearch(t, temporalSource(p.Q), opts).Witness
	if w == nil || w.PendingFrom != 1 || len(w.Prefix) != 2 || len(w.Loop) != 1 {
		t.Fatalf("expected transient trigger and one-tick quotient loop: %+v", w)
	}
	short := opts
	short.Replay = &w.Lasso
	if r := temporal.Check(temporalModel(s), short); r.Verdict != verify.Tested {
		t.Fatalf("unclosed walk accepted: %+v", r)
	}
	l, m := temporalReplay(t, s, p.Class, opts, w)
	if m != 3 || len(l.Prefix) != 3 || len(l.Loop) != 2 {
		t.Fatalf("wrong concrete period or transient: m=%d %+v", m, l)
	}
	if _, _, ok := temporalLift(t, s, p.Class, w.Lasso, m-1); ok {
		t.Fatal("lift succeeded with fewer than three loop traversals")
	}
	t.Logf("D: tight fiber bound m=%d, budget %d rejected, %+v -> %+v", m, m-1, w.Lasso, l)

	dead := Graph{Events: g.Events, Labels: []Label{{Trigger: true}}, Edges: [][]Edge{{{To: -1}}}}
	d := minimize(dead)
	w = temporalSearch(t, temporalSource(d.Q), opts).Witness
	if w == nil || w.Kind != "DEADLOCK" || !slices.Equal(w.Loop, []string{temporal.Terminal}) {
		t.Fatalf("missing synthetic terminal loop: %+v", w)
	}
	temporalReplay(t, temporalSource(dead), d.Class, opts, w)
}
