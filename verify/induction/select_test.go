package induction_test

import (
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify/induction"
)

type flags struct{ x, y, bad bool }

func flagModel() induction.Model[flags, int] {
	return induction.Model[flags, int]{
		Width:      3,
		Target:     "working",
		Events:     []int{0},
		EventNames: []string{"Tick"},
		Initial:    func() flags { return flags{} },
		MakeState:  func(b []bool) flags { return flags{b[0], b[1], b[2]} },
		Describe:   func(s flags) induction.State { return induction.State{"x": s.x, "y": s.y, "bad": s.bad} },
		Safe:       func(s flags) bool { return !s.bad },
	}
}

func TestMutualSupportAndOptionalReduction(t *testing.T) {
	m := flagModel()
	// Neither noX nor noY is inductive alone. The first failure of P needs
	// noX, then preserving noX needs noY, in reverse declaration order.
	m.Step = func(s flags, _ int) flags { return flags{s.y, s.x, s.x} }
	m.IDs = []string{"noY", "alsoSafe", "noX"}
	m.Predicates = []func(flags) bool{
		func(s flags) bool { return !s.y }, m.Safe, func(s flags) bool { return !s.x },
	}
	for _, limit := range []uint64{8, 16} {
		r := induction.Select(m, limit)
		checkPartition(t, m.IDs, r)
		if r.Pairs > limit || r.Rounds != 1 || !slices.Equal(r.Kept, m.IDs) || r.Witness != nil {
			t.Fatalf("limit %d: replaced a complete fixed point with a partial trial: %+v", limit, r)
		}
	}
	r := induction.Select(m, 100)
	checkPartition(t, m.IDs, r)
	if !slices.Equal(r.Kept, []string{"noY", "noX"}) || r.Witness != nil || r.Rounds != 1 {
		t.Fatalf("jointly inductive pair not retained: %+v", r)
	}
	if d := r.Dropped[0]; d.Reason != "redundant" || d.Witness != nil {
		t.Fatalf("redundancy is not a counterexample: %+v", d)
	}
}

func TestRefutationsRestartFromTheWeakerRegion(t *testing.T) {
	m := flagModel()
	m.Step = func(s flags, _ int) flags { return flags{true, s.x, s.y} }
	m.IDs = []string{"noY", "requiresX", "noX"}
	m.Predicates = []func(flags) bool{
		func(s flags) bool { return !s.y },
		func(s flags) bool { return s.x },
		func(s flags) bool { return !s.x },
	}
	// One full round plus a replay does not buy a second round.
	if r := induction.Select(m, 9); r.Bound == "" || r.Pairs != 9 || r.Witness != nil {
		t.Fatalf("reset budget after elimination: %+v", r)
	}
	r := induction.Select(m, 22)
	checkPartition(t, m.IDs, r)
	witness := func(before flags, failed string) *induction.StepWitness {
		return &induction.StepWitness{Before: m.Describe(before), Event: "Tick", After: m.Describe(m.Step(before, 0)), Failed: failed}
	}
	want := []induction.Removal{
		{ID: "noY", Round: 2, Reason: "not preserved", Witness: witness(flags{x: true}, "noY")},
		{ID: "requiresX", Reason: "false initially"},
		{ID: "noX", Round: 1, Reason: "not preserved", Witness: witness(flags{}, "noX")},
	}
	if r.Rounds != 3 || r.Pairs != 22 || !reflect.DeepEqual(r.Dropped, want) || !reflect.DeepEqual(r.Witness, witness(flags{y: true}, "working")) {
		t.Fatalf("wrong elimination evidence: %+v, target: %+v", r, r.Witness)
	}
}

func TestFirstWitnessUsesFieldAndConstructorOrder(t *testing.T) {
	m := flagModel()
	m.Events = []int{7, 5, 2}
	m.EventNames = []string{"Stay", "Z", "A"}
	m.Step = func(s flags, e int) flags {
		s.bad = (s.x || s.y) && e != 7
		return s
	}
	r := induction.Select(m, 9)
	checkPartition(t, nil, r)
	want := &induction.StepWitness{
		Before: m.Describe(flags{y: true}), Event: "Z", After: m.Describe(flags{y: true, bad: true}), Failed: "working",
	}
	if !reflect.DeepEqual(r.Witness, want) {
		t.Fatalf("not the least failing input: %+v", r.Witness)
	}
}

func TestAllEventsAndExactFrontier(t *testing.T) {
	m := flagModel()
	m.Events = []int{2, 1}
	m.EventNames = []string{"Left", "Right"}
	m.Step = func(s flags, e int) flags {
		s.bad = s.x && s.y && e == 1
		return s
	}
	// The later event on row 110 fails; the replay is the 15th visit.
	if r := induction.Select(m, 15); r.Witness == nil || r.Witness.Event != "Right" || r.Pairs != 15 {
		t.Fatalf("last eligible event omitted: %+v", r)
	}
	m.Step = func(s flags, _ int) flags { return s }
	for _, limit := range []uint64{0, 1, 15, 16} {
		r := induction.Select(m, limit)
		if r.Pairs != limit || (r.Bound != "") != (limit < 16) || r.Problem != "" {
			t.Fatalf("limit %d: %+v", limit, r)
		}
	}
	m.EventNames = m.EventNames[:1]
	if r := induction.Select(m, 16); r.Problem == "" {
		t.Fatalf("accepted incomplete alphabet: %+v", r)
	}
}

func TestRefutationsRequireReproducibleExecutions(t *testing.T) {
	m := flagModel()
	m.IDs = []string{"noX", "noY"}
	m.Predicates = []func(flags) bool{func(s flags) bool { return !s.x }, func(s flags) bool { return !s.y }}
	m.Step = func(flags, int) flags { return flags{x: true, y: true} }
	if r := induction.Select(m, 1); r.Bound == "" || len(r.Dropped) != 0 || r.Pairs != 1 {
		t.Fatalf("dropped without confirmation: %+v", r)
	}
	// A single confirmed transition can refute both helpers, but neither
	// may disappear from this round's predecessor filter before it ends.
	r := induction.Select(m, 17)
	checkPartition(t, m.IDs, r)
	if len(r.Dropped) != 2 || r.Rounds != 2 || r.Pairs != 17 || r.Witness != nil {
		t.Fatalf("simultaneous refutation did not share a replay: %+v", r)
	}
	for _, d := range r.Dropped {
		if d.Witness == nil || d.Witness.Failed != d.ID || d.Round != 1 {
			t.Fatalf("wrong helper witness: %+v", d)
		}
	}
	flip := false
	m.Step = func(flags, int) flags {
		flip = !flip
		return flags{x: flip}
	}
	if r := induction.Select(m, 17); r.Problem == "" || r.Pairs != 2 || len(r.Dropped) != 0 || r.Witness != nil {
		t.Fatalf("accepted different post-state on replay: %+v", r)
	}
	m.Step = func(flags, int) flags { return flags{x: true} }
	m.Predicates[0] = func(s flags) bool {
		if !s.x {
			return true
		}
		flip = !flip
		return !flip
	}
	if r := induction.Select(m, 17); r.Problem == "" || len(r.Dropped) != 0 || r.Witness != nil {
		t.Fatalf("accepted inconsistent predicate on replay: %+v", r)
	}
}

func TestInconsistentBaseOrTargetIsNotEvidence(t *testing.T) {
	m := flagModel()
	m.IDs = []string{"hint"}
	first := true
	m.Predicates = []func(flags) bool{func(flags) bool {
		if first {
			first = false
			return false
		}
		return true
	}}
	if r := induction.Select(m, 8); r.Problem == "" || len(r.Dropped) != 0 || r.Pairs != 0 {
		t.Fatalf("accepted a nonreproducible base failure: %+v", r)
	}
	m.Step = func(flags, int) flags { return flags{bad: true} }
	unsafe := false
	m.Safe = func(s flags) bool {
		if !s.bad {
			return true
		}
		unsafe = !unsafe
		return !unsafe
	}
	if r := induction.Select(m, 8); r.Problem == "" || r.Witness != nil || r.Pairs != 2 {
		t.Fatalf("published an unconfirmed target failure: %+v", r)
	}
}

func TestSelectionBoundsBeforeLargeAllocations(t *testing.T) {
	m := flagModel()
	for _, width := range []int{64, 65, math.MaxInt} {
		m.Width = width
		if r := induction.Select(m, 10); r.Bound == "" || r.Pairs != 0 {
			t.Fatalf("width %d: %+v", width, r)
		}
	}
	m.Width = 3
	m.IDs = make([]string, induction.MaxCandidates+1)
	m.Predicates = make([]func(flags) bool, len(m.IDs))
	if r := induction.Select(m, 10); r.Bound == "" || r.Pairs != 0 {
		t.Fatalf("oversized generated pool: %+v", r)
	}
}
