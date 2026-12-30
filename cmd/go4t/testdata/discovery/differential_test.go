package discovery

import (
	"math"
	"slices"
	"strings"
	"testing"
)

// compareLaw transports a nonzero observation in old field order, not a
// newly fitted level. Domain: simultaneous, constant, always-enabled updates
// over wrapping Int. A nonzero change is therefore witnessed in one step
// from initial(), not merely at a possibly unreachable induction state.
func compareLaw(old, next model, c vector) (string, []string) {
	if !old.rectangular() || !next.rectangular() {
		return "INCOMPARABLE", nil
	}
	if len(c) != len(old.fields) || !slices.ContainsFunc(c, func(x int64) bool { return x != 0 }) {
		return "UNKNOWN", nil
	}
	if _, ok := differentialAlign(old.events, next.events, nil); !ok {
		return "INCOMPARABLE", nil
	}
	aligned, ok := differentialAlign(old.fields, next.fields, c)
	if !ok {
		return "INCOMPARABLE", nil
	}
	for _, d := range old.deltas {
		if dot(c, d) != 0 {
			return "UNKNOWN", nil
		}
	}
	if dot(aligned, next.start) != dot(c, old.start) {
		return "LOST", []string{}
	}
	for i, d := range next.deltas {
		if dot(aligned, d) != 0 {
			return "LOST", []string{next.events[i]}
		}
	}
	return "PRESERVED", nil
}

// Consume each label once. Equal lengths then require a bijection even if
// both sides repeat the same name. Events need no coefficients.
func differentialAlign(old, next []string, c vector) (vector, bool) {
	if len(old) == 0 || len(next) != len(old) {
		return nil, false
	}
	index := make(map[string]int, len(old))
	for i, name := range old {
		index[name] = i
	}
	var aligned vector
	if c != nil {
		aligned = make(vector, len(c))
	}
	for i, name := range next {
		j, ok := index[name]
		if name == "" || !ok {
			return nil, false
		}
		delete(index, name)
		if c != nil {
			aligned[i] = c[j]
		}
	}
	return aligned, true
}

// A next-version law is NEW only with a witness against the old version.
func differentialReverse(old, next model, nextC vector) (string, []string) {
	status, trace := compareLaw(next, old, nextC)
	if status == "LOST" {
		return "NEW", trace
	}
	return status, trace
}

func differentialReplay(t *testing.T, m model, c vector, level int64, trace []string) {
	t.Helper()
	src := m.source() + m.observation(c)
	state := "initial()"
	if len(trace) == 1 {
		src += "law before() { measure(initial()) == " + literal(level) + " } proof { refl }\n"
		state = "step(initial(), " + trace[0] + ")"
	}
	src += "law violation() { measure(" + state + ") != " + literal(level) + " } proof { refl }\n"
	if out, code := checkGT(t, src); code != 0 {
		t.Fatalf("replay %v against %d: %s", trace, level, out)
	}
	t.Logf("first violating prefix %v, old level %d", trace, level)
}

func TestDifferential(t *testing.T) {
	old := model{[]string{"x", "y", "z"}, vector{3, 4, 0}, []string{"Move", "Tick"}, []vector{{2, 3, 0}, {0, 0, 1}}}
	// Two rows in three dimensions: take their cross product, then certify.
	u, v := old.deltas[0], old.deltas[1]
	c := vector{u[1]*v[2] - u[2]*v[1], u[2]*v[0] - u[0]*v[2], u[0]*v[1] - u[1]*v[0]}
	level := dot(c, old.start)
	if out, code := checkGT(t, old.certificate(c)); code != 0 {
		t.Fatal(out)
	}
	// Reorder both axes, change the start within its level, and preserve
	// one event only modulo 2^64. Independently permute the checker input.
	next := model{[]string{"z", "y", "x"}, vector{8, 7, 5}, []string{"Tick", "Move"}, []vector{{1, math.MinInt64, 0}, {0, 6, 4}}}
	nc := vector{c[2], c[1], c[0]}
	if status, trace := compareLaw(old, next, c); status != "PRESERVED" || trace != nil || dot(nc, next.start) != level {
		t.Fatalf("reorder: %s %v", status, trace)
	}
	if out, code := checkGT(t, next.certificate(nc)); code != 0 {
		t.Fatal(out)
	}
	next.deltas[0][2]++
	status, trace := compareLaw(old, next, c)
	if status != "LOST" || !slices.Equal(trace, []string{"Tick"}) {
		t.Fatalf("mutation: %s %v", status, trace)
	}
	if out, code := checkGT(t, next.certificate(nc)); code != 1 || !strings.Contains(out, "law conserved: stuck normal forms differ") {
		t.Fatalf("expected conservation failure: %s", out)
	}
	differentialReplay(t, next, nc, level, trace)
	if s, p := compareLaw(next, old, nc); s != "UNKNOWN" || p != nil {
		t.Fatalf("invalid baseline: %s %v", s, p)
	}
	if s, p := differentialReverse(next, old, c); s != "NEW" || !slices.Equal(p, trace) {
		t.Fatalf("repair: %s %v", s, p)
	}

	next.deltas[0][2]--
	next.start[2]++
	// The rebased certificate succeeds, but the old level fails at entry.
	if out, code := checkGT(t, next.certificate(nc)); code != 0 {
		t.Fatal(out)
	}
	status, trace = compareLaw(old, next, c)
	if status != "LOST" || trace == nil || len(trace) != 0 {
		t.Fatalf("changed start: %s %v", status, trace)
	}
	differentialReplay(t, next, nc, level, trace)
}

func TestDifferentialDomain(t *testing.T) {
	old := requests(false)
	c := vector{1, -1, -1, -1}
	for _, bad := range []vector{nil, {1}, {0, 0, 0, 0}} {
		if s, p := compareLaw(old, old, bad); s != "UNKNOWN" || p != nil {
			t.Fatalf("observation %v: %s %v", bad, s, p)
		}
	}
	for _, label := range []string{"", "other", old.fields[1], "Other", old.events[1]} {
		next := requests(false)
		if label == "Other" || label == old.events[1] {
			next.events[0] = label
		} else {
			next.fields[0] = label
		}
		if s, p := compareLaw(old, next, c); s != "INCOMPARABLE" || p != nil {
			t.Fatalf("label %q: %s %v", label, s, p)
		}
	}
}
