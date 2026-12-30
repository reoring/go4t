package discovery

import (
	"encoding/base64"
	"fmt"
	"math"
	"strings"
	"testing"
)

type guardCube struct{ mask, value int }

func (g guardCube) accepts(p int) bool { return p&g.mask == g.value }

type guardState struct {
	phase int
	x     [5]int64
}

type guardRow struct {
	name string
	when guardCube
	out  guardState
}

// Conditional rows replace the state. Unconditional rows add in every phase
// and toggle an unrelated parity bit, even before setup and during recovery.
func (r guardRow) apply(s guardState) guardState {
	if r.when.mask == 0 {
		s.phase ^= 4
		for i, d := range r.out.x {
			s.x[i] += d
		}
	} else if r.when.accepts(s.phase) {
		return r.out
	}
	return s
}

type guardLaw struct {
	guardCube
	c [5]int64
}

func guardDiscover(t *testing.T, start guardState, rows []guardRow) []guardLaw {
	// Flags alone determine successors: exact phase reachability, but only
	// one predecessor per phase for numeric samples. Proof is separate.
	samples := []guardState{start}
	var seen [8]bool
	for i := 0; i < len(samples); i++ {
		s := samples[i]
		if !seen[s.phase] {
			seen[s.phase] = true
			for _, r := range rows {
				samples = append(samples, r.apply(s))
			}
		}
	}
	var laws []guardLaw
	vacuous, pairs, fits := 0, 0, 0
	for mask := range 8 { // Every proper submask is visited first.
		for value := range 8 {
			if value&^mask != 0 {
				continue
			}
			g := guardCube{mask, value}
			witness := false
			for p, reached := range seen {
				witness = witness || (reached && g.accepts(p))
			}
			if !witness {
				vacuous++
				continue
			}
			directions(len(start.x), 1, func(c vector, width int) bool {
				if width < 2 {
					return true
				}
				pairs++
				for _, s := range samples {
					if g.accepts(s.phase) && dot(c, s.x[:]) != 0 {
						return true
					}
				}
				fits++
				for _, l := range laws {
					if l.c == [5]int64(c) && l.mask&mask == l.mask && l.accepts(value) {
						return true
					}
				}
				laws = append(laws, guardLaw{g, [5]int64(c)})
				return true
			})
		}
	}
	t.Logf("%d samples, %d vacuous cubes rejected, %d cube × ternary relation pairs, %d fits, weakest %v", len(samples), vacuous, pairs, fits, laws)
	return laws
}

func (g guardCube) expr() string {
	var terms []string
	for i, f := range []string{"s.p", "s.q", "s.r"} {
		if g.mask&(1<<i) != 0 {
			if g.value&(1<<i) == 0 {
				f = "!" + f
			}
			terms = append(terms, f)
		}
	}
	if len(terms) == 0 {
		return "true"
	}
	return strings.Join(terms, " && ")
}

func (s guardState) term(add bool) string {
	var terms []string
	for i, f := range guardFields {
		x := literal(s.x[i])
		if add {
			x = "s." + f + " + " + x
		}
		terms = append(terms, x)
	}
	flags := fmt.Sprintf("%t, %t, %t", s.phase&1 != 0, s.phase&2 != 0, s.phase&4 != 0)
	if add {
		flags = "s.p, s.q, !s.r"
	}
	return "State(" + strings.Join(terms, ", ") + ", " + flags + ")"
}

var guardFields = []string{"available", "allocated", "capacity", "noise", "reserved"}

func (l guardLaw) certificate(start guardState, rows []guardRow) string {
	m := model{fields: guardFields}
	var arms strings.Builder
	for _, r := range rows {
		m.events = append(m.events, r.name)
		body := r.out.term(r.when.mask == 0)
		if r.when.mask != 0 {
			body = "if " + r.when.expr() + " { " + body + " } else { s }"
		}
		fmt.Fprintf(&arms, "    %s => %s\n", r.name, body)
	}
	proof := "match s.p { true | false => match s.q { true | false => match s.r { true | false => " + m.cases() + " } } }"
	return fmt.Sprintf(`package discovery
type State = {%s: Int, p: Bool, q: Bool, r: Bool}
type Event = %s
func initial() State { %s }
func step(s State, e Event) State {
  match e {
%s  }
}
%sfunc active(s State) Bool { %s }
func balance(s State) Int { if active(s) { measure(s) } else { 0 } }
law base() { balance(initial()) == 0 } proof { refl }
law entry(s State, e Event) {
  (if active(s) { 0 } else { balance(step(s, e)) }) == 0
} proof { %s }
law stay(s State, e Event) {
  (if active(s) && active(step(s, e)) { measure(step(s, e)) } else { measure(s) }) == measure(s)
} proof { %s }
`, strings.Join(guardFields, ": Int, "), strings.Join(m.events, " | "), start.term(false), arms.String(), m.observation(l.c[:]), l.expr(), proof, proof)
}

func TestGuardDiscovery(t *testing.T) {
	// p = initialized, q = recovering, r = an unrelated toggle.
	start := guardState{0, [5]int64{0, 0, 7}}
	rows := [...]guardRow{
		{"Boot", guardCube{1, 0}, guardState{1, [5]int64{math.MaxInt64, 0, math.MaxInt64}}},
		{"Fault", guardCube{1, 1}, guardState{3, start.x}},
		{"Resume", guardCube{2, 2}, guardState{1, [5]int64{7, 0, 7}}},
		{"Take", guardCube{}, guardState{0, [5]int64{-1, 1}}},
		{"Grow", guardCube{}, guardState{0, [5]int64{1, 0, 1}}},
		{"Tick", guardCube{}, guardState{0, [5]int64{0, 0, 0, 1}}},
		{"Reserve", guardCube{}, guardState{0, [5]int64{-1, 0, 0, 0, 1}}},
	}
	laws := guardDiscover(t, start, rows[:])
	if len(laws) != 1 || laws[0] != (guardLaw{guardCube{3, 1}, [5]int64{1, 1, -1, 0, 1}}) {
		t.Fatalf("unexpected guarded laws: %v", laws)
	}
	l := laws[0]
	text := l.certificate(start, rows[:])
	if out, status := checkGT(t, text); status != 0 {
		t.Fatal(out)
	}
	t.Logf("allocation.gt base64=%s", base64.StdEncoding.EncodeToString([]byte(text)))
	transfer := rows[3].apply(rows[4].apply(rows[0].apply(start)))
	recovery := rows[1].apply(transfer)
	if transfer != (guardState{1, [5]int64{math.MaxInt64, 1, math.MinInt64}}) || recovery.phase != 3 || rows[2].apply(recovery) != rows[2].out {
		t.Fatalf("transfer or recovery failed: %v -> %v", transfer, recovery)
	}
	t.Logf("%s: base + entry + stay, %d bytes, %d leaves; Boot,Grow,Take %v -> Fault %v -> Resume", l.expr(), len(text), 1+2*8*len(rows), transfer, recovery)
	for _, tc := range []struct {
		drop, mutate int
		path         []int
		want         string
	}{
		{1, -1, nil, "base"}, {2, -1, []int{0, 1}, "stay"},
		{0, 2, []int{0, 1, 2}, "entry"}, {0, 3, []int{0, 3}, "stay"},
	} {
		g, events := l, rows
		g.mask &^= tc.drop
		g.value &^= tc.drop
		if tc.mutate >= 0 {
			events[tc.mutate].out.x[0]--
		}
		s, trace := start, "initial"
		for _, i := range tc.path {
			if g.accepts(s.phase) && dot(g.c[:], s.x[:]) != 0 {
				t.Fatalf("earlier violation at %s", trace)
			}
			s, trace = events[i].apply(s), trace+" -> "+events[i].name
		}
		if !g.accepts(s.phase) || dot(g.c[:], s.x[:]) == 0 {
			t.Fatalf("no violation at %s: %v", trace, s)
		}
		if out, status := checkGT(t, g.certificate(start, events[:])); status != 1 || !strings.Contains(out, "law "+tc.want+": stuck normal forms differ") {
			t.Fatalf("expected %s failure at %s: %s", tc.want, trace, out)
		}
		t.Logf("%s %s failure: %s first bad %v", g.expr(), tc.want, trace, s)
	}
}
