package discovery

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

// flows minimizes the number of events changing the observation. Exclude
// conservation, changes on every event, and single fields padded by constants.
// For k active fields we score (3^k-1)/2 - k directions, not the whole Int ring.
func flows(m model) []vector {
	var active []int
	for j := range m.fields {
		for _, d := range m.deltas {
			if d[j] != 0 {
				active = append(active, j)
				break
			}
		}
	}

	var found []vector
	best := len(m.events) - 1
	c := make(vector, len(m.fields))
	directions(len(active), 1, func(coeff vector, width int) bool {
		if width < 2 {
			return true
		}
		for i, j := range active {
			c[j] = coeff[i]
		}
		support := 0
		for _, d := range m.deltas {
			if dot(c, d) != 0 {
				support++
				if support > best {
					return true
				}
			}
		}
		if support == 0 {
			return true
		}
		if support < best {
			best, found = support, found[:0]
		}
		found = append(found, slices.Clone(c))
		return true
	})
	return found
}

func balanceCertificate(m model, c, change vector) string {
	var b strings.Builder
	b.WriteString(m.source())
	b.WriteString(m.observation(c))
	b.WriteString("func change(e Event) Int {\n  match e {\n")
	for i, e := range m.events {
		fmt.Fprintf(&b, "    %s => %s\n", e, literal(change[i]))
	}
	b.WriteString("  }\n}\n")
	fmt.Fprintf(&b, "law level() { measure(initial()) == %s } proof { refl }\n", literal(dot(c, m.start)))
	fmt.Fprintf(&b, "law balance(s State, e Event) { measure(step(s, e)) == measure(s) + change(e) } proof { %s }\n", m.cases())
	return b.String()
}

func balanceTrace(t *testing.T, m model, c, want vector, path []int, levels vector) {
	t.Helper()
	change := make(vector, len(m.events))
	for i, d := range m.deltas {
		change[i] = dot(c, d)
	}
	if !slices.Equal(change, want) {
		t.Fatalf("%v changes %v, want %v", c, change, want)
	}
	text := balanceCertificate(m, c, change)
	if out, status := checkGT(t, text); status != 0 {
		t.Fatalf("balance %v: %s", c, out)
	}

	// Replay simultaneous updates separately from the accumulated signed flow.
	s := slices.Clone(m.start)
	total := dot(c, s)
	for i, e := range path {
		for j, d := range m.deltas[e] {
			s[j] += d
		}
		total += change[e]
		if got := dot(c, s); got != total || total != levels[i] {
			t.Fatalf("%v prefix %v: measured %d, accumulated %d, want %d", c, path[:i+1], got, total, levels[i])
		}
	}
	t.Logf("%v: %v changes %v; %d bytes, %d branches; path %v levels %v", c, m.events, change, len(text), len(m.events), path, levels)

	i := slices.IndexFunc(change, func(x int64) bool { return x != -x })
	if i < 0 {
		t.Fatal("no change with a distinct opposite sign")
	}
	change[i] = -change[i]
	out, status := checkGT(t, balanceCertificate(m, c, change))
	if status != 1 || !strings.Contains(out, "law balance: stuck normal forms differ") {
		t.Fatalf("wrong sign for %s did not fail balance: %s", m.events[i], out)
	}
}

func TestBalanceRetry(t *testing.T) {
	m := requests(true)
	before, after := flows(requests(false)), flows(m)
	t.Logf("{-1,0,1}, 36 directions each: before %v, after %v", before, after)
	want := vector{1, -1, -1, -1}
	for _, c := range before {
		if slices.Equal(c, want) {
			t.Fatal("reported conservation as a nonzero flow")
		}
	}
	var retry, complete vector
	for _, c := range after {
		switch {
		case slices.Equal(c, want):
			retry = c
		case slices.Equal(c, vector{1, -1, 0, -1}):
			complete = c
		}
	}
	if len(after) != 2 || retry == nil || complete == nil {
		t.Fatalf("expected both one-event flows, got %v", after)
	}
	path := []int{0, 1, 3, 3}
	balanceTrace(t, m, retry, vector{0, 0, 0, -1}, path, vector{0, 0, -1, -2})
	balanceTrace(t, m, complete, vector{0, 1, 0, 0}, path, vector{0, 1, 1, 1})
}

func TestBalanceTransfers(t *testing.T) {
	m := model{
		[]string{"p", "q", "r", "tag"}, vector{math.MaxInt64, 0, 0, 17},
		[]string{"Fill", "Drain", "Move", "Tick"},
		[]vector{{3, 0, 0, 0}, {0, -2, 0, 0}, {-1, 1, 0, 0}, {0, 0, 1, 0}},
	}
	got := flows(m)
	t.Logf("{-1,0,1}, 10 directions on three active fields: %v", got)
	if len(got) != 1 || !slices.Equal(got[0], vector{1, 1, 0, 0}) {
		t.Fatalf("expected a two-event flow ignoring noise and constant, got %v", got)
	}
	const low = math.MinInt64
	balanceTrace(t, m, got[0], vector{3, -2, 0, 0}, []int{0, 0, 2, 3, 1, 1, 1},
		vector{low + 2, low + 5, low + 5, low + 5, low + 3, low + 1, math.MaxInt64})
}
