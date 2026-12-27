package finite_test

import (
	"math"
	"reflect"
	"testing"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/finite"
)

type phase int
type oldPhase int

// Neither the same ordinal with different text nor different ordinals with
// identical text should fool the comparison.
func (phase) String() string { return "new" }
func (p oldPhase) String() string {
	if p == 2 {
		return "new"
	}
	return "old"
}

type facts struct {
	Phase                                 phase
	A, B, C, D, E, F, G, H, I, J, K, L, M bool
}

type oldFacts struct {
	M, L, K, J, I, H, G, F, E, D, C, B, A bool
	Phase                                 oldPhase
}

func oldDecision(f oldFacts) oldPhase {
	if f.A && !f.M {
		return 1
	}
	return f.Phase
}

func decision(f facts) phase {
	if f.A && !f.M {
		return 1
	}
	return f.Phase
}

func TestCompleteProductAndLastMutation(t *testing.T) {
	d := verify.Domain{Variants: map[string][]any{"phase": {phase(0), phase(1), phase(2)}}}
	seen := make(map[facts]bool)
	r := finite.Compare(oldDecision, func(f facts) phase {
		seen[f] = true
		return decision(f)
	}, d)
	if r.Verdict != verify.Exhaustive || r.Checked != 24576 || len(seen) != 24576 {
		t.Fatalf("%+v, %d distinct cases", r, len(seen))
	}
	last := facts{2, true, true, true, true, true, true, true, true, true, true, true, true, true}
	r = finite.Compare(oldDecision, func(f facts) phase {
		if f == last {
			return 0
		}
		return decision(f)
	}, d)
	if r.Verdict != verify.Counterexample || r.Checked != 24576 || len(r.Inputs) != 1 || r.Inputs[0] != last || r.Want != oldPhase(2) || r.Got != phase(0) {
		t.Fatalf("wrong final witness: %+v", r)
	}
}

func TestLimitChecksRealFrontier(t *testing.T) {
	id := func(v bool) bool { return v }
	for _, tc := range []struct {
		limit, checked uint64
		verdict        verify.Verdict
	}{{0, 2, verify.Exhaustive}, {1, 1, verify.Bounded}, {2, 2, verify.Exhaustive}} {
		r := finite.Compare(id, id, verify.Domain{Limit: tc.limit})
		if r.Verdict != tc.verdict || r.Checked != tc.checked {
			t.Errorf("limit %d: %+v", tc.limit, r)
		}
	}
	// The product cardinality does not fit in uint64. Neither counting nor
	// materializing it is necessary to execute exactly the first three cases.
	type wide struct{ A, B, C, D, E, F, G, H, I bool }
	type grid struct{ A, B, C, D, E, F, G, H wide }
	var seen []wide
	r := finite.Compare(func(g grid) bool { return g.H.H }, func(g grid) bool {
		seen = append(seen, g.H)
		return g.H.H
	}, verify.Domain{Limit: 3})
	if r.Verdict != verify.Bounded || r.Checked != 3 || !reflect.DeepEqual(seen, []wide{{}, {I: true}, {H: true}}) {
		t.Fatalf("%+v, visited %v", r, seen)
	}
	constant := func() bool { return true }
	if r := finite.Compare(constant, constant, verify.Domain{Limit: 1}); r.Verdict != verify.Exhaustive || r.Checked != 1 {
		t.Fatalf("empty product: %+v", r)
	}
}

func TestReplayTypedScalars(t *testing.T) {
	original := func(flag bool, n int64) int64 {
		if flag {
			return n - 1
		}
		return n
	}
	inputs := []any{true, int64(math.MinInt64)}
	mutant := func(_ bool, n int64) int64 { return n }
	r := finite.Replay(original, mutant, inputs)
	if r.Verdict != verify.Counterexample || r.Checked != 1 || !reflect.DeepEqual(r.Inputs, inputs) || r.Want != int64(math.MaxInt64) || r.Got != int64(math.MinInt64) {
		t.Fatalf("wrong replay: %+v", r)
	}
	if r := finite.Replay(original, mutant, []any{false, int64(0)}); r.Verdict != verify.Tested || r.Checked != 1 {
		t.Fatalf("a matching replay cannot prove equality: %+v", r)
	}
	for _, bad := range [][]any{{true}, {true, 0}, {true, 1.0}, {true, "0"}, {true, nil}, {int64(0), false}} {
		if r := finite.Replay(original, mutant, bad); r.Verdict != verify.Unsupported || r.Checked != 0 {
			t.Errorf("accepted %v: %+v", bad, r)
		}
	}
}

func TestRejectLossySignaturesAndMissingDomains(t *testing.T) {
	id := func(v bool) bool { return v }
	ints := func(n int64) int64 { return n }
	strings := func(s string) string { return s }
	phases := func(p phase) phase { return p }
	private := func(x struct{ hidden bool }) bool { return x.hidden }
	type Inner struct{ Flag bool }
	promoted := func(x struct{ Inner }) bool { return x.Flag }
	direct := func(x Inner) bool { return x.Flag }
	for _, tc := range []struct {
		name                string
		original, generated any
		domain              verify.Domain
	}{
		{"missing int64", ints, ints, verify.Domain{}},
		{"missing string", strings, strings, verify.Domain{Strings: []string{}}},
		{"missing enum", phases, phases, verify.Domain{}},
		{"untyped ordinal", phases, phases, verify.Domain{Variants: map[string][]any{"phase": {0}}}},
		{"wrong enum type", phases, phases, verify.Domain{Variants: map[string][]any{"phase": {oldPhase(0)}}}},
		{"duplicate ordinal", phases, phases, verify.Domain{Variants: map[string][]any{"phase": {phase(0), phase(0)}}}},
		{"truncation", func(int32) int64 { return 0 }, ints, verify.Domain{Ints: []int64{1 << 40}}},
		{"hidden", private, private, verify.Domain{}},
		{"promoted", promoted, direct, verify.Domain{}},
		{"extra field", func(struct{ Flag, More bool }) bool { return true }, direct, verify.Domain{}},
		{"result fields", func() Inner { return Inner{} }, func() struct{ Other bool } { return struct{ Other bool }{} }, verify.Domain{}},
		{"pointer", func(*bool) bool { return true }, func(*bool) bool { return true }, verify.Domain{}},
		{"slice result", func() []bool { return nil }, func() []bool { return nil }, verify.Domain{}},
		{"nil", nil, id, verify.Domain{}},
		{"typed nil", (func(bool) bool)(nil), id, verify.Domain{}},
		{"argument count", func() bool { return false }, id, verify.Domain{}},
		{"result count", func(bool) (bool, bool) { return true, true }, id, verify.Domain{}},
		{"variadic", func(...bool) bool { return true }, id, verify.Domain{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := finite.Compare(tc.original, tc.generated, tc.domain)
			if r.Verdict != verify.Unsupported || r.Checked != 0 || r.Reason == "" {
				t.Fatalf("expected rejection before execution: %+v", r)
			}
		})
	}
}

func TestPanicIsNotEvidence(t *testing.T) {
	r := finite.Compare(func(v bool) bool { return v }, func(v bool) bool {
		if v {
			panic("no result")
		}
		return false
	}, verify.Domain{})
	if r.Verdict != verify.Unknown || r.Checked != 1 || !reflect.DeepEqual(r.Inputs, []any{true}) {
		t.Fatalf("wrong panic report: %+v", r)
	}
}
