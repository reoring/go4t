package mutation

import (
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/finite"
)

func TestCoverageLaws(t *testing.T) {
	type decision func(verified, fresh bool) bool
	baseline := func(v, f bool) bool { return v && f }
	mutants := []string{"skip-verification", "skip-freshness", "accept-empty", "deny-all"}
	variants := []decision{
		func(_, f bool) bool { return f },
		func(v, _ bool) bool { return v },
		func(v, f bool) bool { return v == f },
		func(bool, bool) bool { return false },
	}
	laws := []struct {
		name  string
		holds func(verified, fresh, allowed bool) bool
		want  []Outcome
	}{
		{"verified", func(v, _, a bool) bool { return !a || v }, []Outcome{Caught, Survived, Caught, Survived}},
		{"fresh", func(_, f, a bool) bool { return !a || f }, []Outcome{Survived, Caught, Caught, Survived}},
		{"grant", func(v, f, a bool) bool { return !v || !f || a }, []Outcome{Survived, Survived, Survived, Caught}},
		{"deny-unready", func(v, f, a bool) bool { return v && f || !a }, []Outcome{Caught, Caught, Caught, Survived}},
	}
	// Outside the declared corpus: an unavailable decision, not a denial.
	partial := func(v, f bool) bool {
		if v && f {
			panic("decision unavailable")
		}
		return false
	}
	properties := make([]string, len(laws))
	cells := make([][]Outcome, len(laws))
	withPartial := make([][]Outcome, len(laws))
	for i, law := range laws {
		properties[i] = law.name
		id := verify.FailureID{Domain: "finite", Property: law.name, Kind: "violation"}
		protocol := "bool-pair/" + law.name
		check := func(subject string, run decision) verify.Assessment {
			t.Helper()
			want := func(bool, bool) bool { return true }
			got := func(v, f bool) bool { return law.holds(v, f, run(v, f)) }
			r := finite.Compare(want, got, verify.Domain{})
			a := verify.Assessment{Subject: subject, Protocol: protocol, Outcome: verify.Inconclusive}
			switch {
			case r.Verdict == verify.Exhaustive && r.Checked == 4:
				a.Outcome = verify.Passed
			case r.Verdict == verify.Counterexample:
				w := finite.Replay(want, got, r.Inputs)
				if w.Verdict != verify.Counterexample || w.Want != true || w.Got != false {
					t.Fatalf("%s/%s: unconfirmed witness %+v", law.name, subject, w)
				}
				a.Outcome, a.Failure = verify.Failed, id
			case r.Verdict != verify.Unknown:
				t.Fatalf("%s/%s: unexpected report %+v", law.name, subject, r)
			}
			return a
		}
		base := check("both", baseline)
		detect := func(name string, run decision) Outcome {
			plan := Mutation{Name: name, Baseline: "both", Variant: name, Protocol: protocol, Expected: []verify.FailureID{id}}
			return Evaluate(plan, base, check(name, run))
		}
		withPartial[i] = make([]Outcome, len(mutants)+1)
		cells[i] = withPartial[i][:len(mutants)]
		for j, name := range mutants {
			cells[i][j] = detect(name, variants[j])
		}
		withPartial[i][len(mutants)] = detect("partial", partial)
		if !slices.Equal(cells[i], law.want) {
			t.Fatalf("%s: got %v, want %v", law.name, cells[i], law.want)
		}
	}
	incomplete, err := Coverage(properties, append(mutants, "partial"), withPartial, 10)
	if err != nil || incomplete.Complete || incomplete.Minimum || !slices.Equal(incomplete.Uncovered, []string{"partial"}) {
		t.Fatalf("unknown decision: %+v, %v", incomplete, err)
	}
	got, err := Coverage(properties, mutants, cells, 10)
	if err != nil || !got.Complete || !got.Minimum || got.Bounded || len(got.Uncovered) != 0 || !slices.Equal(got.Properties, []string{"grant", "deny-unready"}) {
		t.Fatalf("minimum: %+v, %v", got, err)
	}
	for _, budget := range []int{0, got.Work - 1} {
		cut, err := Coverage(properties, mutants, cells, budget)
		if err != nil || !cut.Complete || !cut.Bounded || cut.Work != budget || cut.Minimum || len(cut.Properties) != 0 {
			t.Errorf("budget %d: %+v, %v", budget, cut, err)
		}
	}
}

func TestCoverageNotGreedy(t *testing.T) {
	// Taking the largest row first needs three rows. The two optimal pairs
	// differ only in which copy of the left row they use.
	got, err := Coverage([]string{"largest", "left", "right", "another-left"}, []string{"a", "b", "c", "d", "e", "f"}, [][]Outcome{
		{Caught, Caught, Caught, Caught, Survived, Survived},
		{Caught, Caught, Survived, Survived, Caught, Survived},
		{Survived, Survived, Caught, Caught, Survived, Caught},
		{Caught, Caught, Survived, Survived, Caught, Survived},
	}, 10)
	if err != nil || !got.Minimum || !slices.Equal(got.Properties, []string{"left", "right"}) {
		t.Fatalf("minimum in declaration order: %+v, %v", got, err)
	}
}

func TestCoverageEvidence(t *testing.T) {
	for _, gap := range []Outcome{"", InvalidMutant, Inconclusive, BaselineFailed} {
		// Even a known full cover isn't a certified minimum with an unknown row.
		got, err := Coverage([]string{"one", "two", "partial"}, []string{"a", "b"}, [][]Outcome{
			{Caught, Survived}, {Survived, Caught}, {Caught, gap},
		}, 10)
		if err != nil || got.Complete || got.Minimum || len(got.Properties) != 0 || len(got.Uncovered) != 0 {
			t.Errorf("gap %q: %+v, %v", gap, got, err)
		}
	}
	for _, tc := range []struct {
		cell     Outcome
		complete bool
	}{
		{Survived, true}, {WrongFailure, true}, {"", false}, {Inconclusive, false}, {InvalidMutant, false}, {BaselineFailed, false},
	} {
		got, err := Coverage([]string{"law"}, []string{"miss", "hit", "other"}, [][]Outcome{{tc.cell, Caught, WrongFailure}}, 10)
		if err != nil || got.Complete != tc.complete || got.Minimum || !slices.Equal(got.Uncovered, []string{"miss", "other"}) {
			t.Errorf("miss %q: %+v, %v", tc.cell, got, err)
		}
	}
}

func TestCoverageInvalid(t *testing.T) {
	p, m := []string{"law"}, []string{"mutant"}
	one := [][]Outcome{{Caught}}
	for _, tc := range []struct {
		properties, mutants []string
		cells               [][]Outcome
		budget              int
	}{
		{nil, m, nil, 1}, {p, nil, [][]Outcome{{}}, 1},
		{[]string{" "}, m, one, 1}, {p, []string{""}, one, 1},
		{[]string{"a", "a"}, m, [][]Outcome{{Caught}, {Caught}}, 1},
		{p, []string{"b", "b"}, [][]Outcome{{Caught, Caught}}, 1},
		{p, m, nil, 1}, {p, m, [][]Outcome{{}}, 1},
		{p, m, [][]Outcome{{"FAILED"}}, 1}, {p, m, one, -1},
	} {
		if got, err := Coverage(tc.properties, tc.mutants, tc.cells, tc.budget); err == nil || got.Minimum {
			t.Errorf("invalid matrix %+v: %+v, %v", tc, got, err)
		}
	}
}
