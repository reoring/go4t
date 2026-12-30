package symbolic

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"

	v "github.com/reoring/go4t/verify/symbolic"
)

func TestPredicateRenderUnderNewBinder(t *testing.T) {
	const source = `package shadow

type Color = Red | Green | Blue
type State = {color: Color, head: Int, enabled: Bool}
type Event = Keep
func initial() State { State(Red, 0, false) }
func step(s State, e Event) State { s }
func safe(s State) Bool { match s.color { Blue => false | _ => true } }
func hint(row State) Bool {
  let head = row.head
  let enabled = row.enabled
  let row = row.color
  if enabled {
    match row { Red => head == -9223372036854775808 | _ => false }
  } else { head < 0 }
}
`
	ctx := context.Background()
	read := func(text, hint string) *Model {
		t.Helper()
		m, err := load(ctx, Request{Files: map[string][]byte{"model.gt": []byte(text)}, Target: "safe", Predicates: []string{hint}})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := read(source, "hint")
	bad := simplify(m, m.op("!", "Bool", m.Safe, nil, nil))
	pool, err := candidates(ctx, m, []Predicate{{Expr: bad}}, v.Trace{}, &v.Work{Limits: v.DefaultLimits()})
	if err != nil || len(pool) == 0 {
		t.Fatalf("no hint: %v", err)
	}
	// This enum has no Eq instance. Both remaining colors must be available
	// as distinctions even though the source never tests Green.
	for i := range 2 {
		test := m.op("==", "Bool", m.field(0), m.literal("Color", int64(i)), nil)
		if !slices.ContainsFunc(pool, func(p Predicate) bool { return predicateKey(p.Expr) == test }) {
			t.Errorf("missing enum distinction %d", i)
		}
	}
	expr := render(m, pool[0].Expr, "head")
	roundtrip := read(source+"func recovered(head State) Bool { "+expr+" }\n", "recovered")
	for color := range int64(3) {
		for _, n := range []int64{math.MinInt64, -1, 0} {
			for enabled := range int64(2) {
				state := []int64{color, n, enabled}
				want := enabled == 1 && color == 0 && n == math.MinInt64 || enabled == 0 && n < 0
				if got := roundtrip.Hints[0].Value(state) != 0; got != want {
					t.Fatalf("%s on %v: got %t, want %t", expr, state, got, want)
				}
			}
		}
	}
}

func TestPredicateWrappingAndExpansion(t *testing.T) {
	m := &Model{Fields: []Field{{"n", "Int"}}}
	lit := func(n int64) *Expr { return m.literal("Int", n) }
	for _, tc := range []struct {
		op           string
		a, b, result int64
	}{
		{"+", math.MaxInt64, 1, math.MinInt64},
		{"-", math.MinInt64, 1, math.MaxInt64},
		{"*", 1 << 62, 4, 0},
	} {
		got := simplify(m, m.op(tc.op, "Int", lit(tc.a), lit(tc.b), nil))
		if got != lit(tc.result) {
			t.Errorf("%d %s %d: got %v, want %d", tc.a, tc.op, tc.b, got, tc.result)
		}
	}
	n := m.field(0)
	m.Safe = simplify(m, m.op(">", "Bool", m.op("+", "Int", n, lit(1), nil), n, nil))
	if m.Safe.Value([]int64{0}) != 1 || m.Safe.Value([]int64{math.MaxInt64}) != 0 {
		t.Fatal("assumed an increment is always increasing")
	}
	// Repeated doubling has a linear DAG, but rendering it as a tree is
	// exponential. A cut must not publish part of the predicate.
	double := n
	for range 30 {
		double = m.op("+", "Int", double, double, nil)
	}
	m.Hints = []*Expr{m.op("==", "Bool", double, n, nil)}
	bad := m.op("!", "Bool", m.Safe, nil, nil)
	pool, err := candidates(context.Background(), m, []Predicate{{Expr: bad}}, v.Trace{}, &v.Work{Limits: v.DefaultLimits()})
	if !errors.Is(err, v.ErrLimit) || len(pool) != 0 {
		t.Fatalf("published an oversized expression: %v, %v", pool, err)
	}
}
