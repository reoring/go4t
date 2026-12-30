package symbolic

import (
	"context"
	"errors"
	"math"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/smt"
	v "github.com/reoring/go4t/verify/symbolic"
)

func smtZ3Context(t *testing.T) context.Context {
	t.Helper()
	if _, err := exec.LookPath("z3"); err != nil {
		t.Skip("z3 not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func smtUniverse(context.Context, uint64, int) ([]v.Cube, error) {
	return []v.Cube{{}}, nil
}

func TestHybridIncrement(t *testing.T) {
	ctx := smtZ3Context(t)
	m := &Model{Fields: []Field{{"a", "Int"}, {"b", "Int"}}}
	a, b := m.field(0), m.field(1)
	eq := func(x, y *Expr) *Expr { return m.op("==", "Bool", x, y, nil) }
	boundary := m.op("&&", "Bool", eq(a, m.literal("Int", math.MaxInt64)), eq(b, m.literal("Int", math.MinInt64)), nil)
	inc := m.op("+", "Int", a, m.literal("Int", 1), nil)
	m.Next = [][]*Expr{{inc, b}, {inc, b}}
	m.Permit = []*Expr{m.boolean(true), boundary}
	post := hybridPost(m, []Predicate{{Expr: eq(a, b)}}, smtUniverse, &v.Work{Limits: v.DefaultLimits()})
	for _, tc := range []struct {
		from  uint64
		event int
		want  []v.Cube
	}{
		{1, 0, []v.Cube{{Known: 1}}},           // cannot remain equal
		{0, 1, []v.Cube{{Known: 1, Value: 1}}}, // must become equal on wrap
		{1, 1, nil},                            // denied for this source
		{0, 0, []v.Cube{{}}},                   // either outcome, still compressed
	} {
		got, err := post(ctx, tc.from, tc.event)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Fatalf("post(%d,%d) = %v, %v; want %v", tc.from, tc.event, got, err, tc.want)
		}
	}
}

// The guard leaves exactly three signed inputs. Compare the generated QF_BV
// image of every source block with all legal concrete steps in that domain.
func TestHybridQFBVImage(t *testing.T) {
	ctx := smtZ3Context(t)
	m := &Model{Fields: []Field{{"f", "Bool"}, {"n", "Int"}, {"k", "Kind"}}, Enums: map[string][]string{"Kind": {"A", "B", "C"}}}
	f, n, k := m.field(0), m.field(1), m.field(2)
	lit := func(x int64) *Expr { return m.literal("Int", x) }
	pred := func(op string, a, b *Expr) *Expr { return m.op(op, "Bool", a, b, nil) }
	is := func(x int64) *Expr { return pred("==", k, m.literal("Kind", x)) }
	bound := pred("||", pred("<=", n, lit(math.MinInt64)), pred(">", n, lit(math.MaxInt64-2)))
	m.Permit = []*Expr{pred("&&", bound, pred("!", pred("&&", f, is(2)), nil))}
	// An unused enum code would admit an extra flag value.
	valid := pred("||", is(0), pred("||", is(1), is(2)))
	flag := pred("||", pred("!", valid, nil), pred("!=", f, pred("<", n, lit(0))))
	double := m.op("*", "Int", n, lit(2), nil)
	value := m.op("ite", "Int", f, m.op("+", "Int", n, lit(1), nil), m.op("-", "Int", double, lit(1), nil))
	kind := m.op("ite", "Kind", f, m.literal("Kind", 1), m.op("ite", "Kind", is(0), m.literal("Kind", 2), k))
	m.Next = [][]*Expr{{flag, value, kind}}
	active := []Predicate{{Expr: f}, {Expr: pred(">=", n, lit(0))}, {Expr: is(2)}}
	post := hybridPost(m, active, smtUniverse, &v.Work{Limits: v.DefaultLimits()})
	var image [8][8]bool
	for bit := int64(0); bit <= 1; bit++ {
		for _, x := range []int64{math.MinInt64, math.MaxInt64 - 1, math.MaxInt64} {
			for mode := int64(0); mode < 3; mode++ {
				if bit == 1 && mode == 2 {
					continue
				}
				next := []int64{bit, x*2 - 1, mode}
				if x < 0 {
					next[0] = 1 - bit
				}
				if bit == 1 {
					next[1], next[2] = x+1, 1
				} else if mode == 0 {
					next[2] = 2
				}
				from := project(active, []int64{bit, x, mode})
				image[from][project(active, next)] = true
			}
		}
	}
	for from := range image {
		row, err := post(ctx, uint64(from), 0)
		if err != nil {
			t.Fatalf("source %d: %v", from, err)
		}
		for to, want := range image[from] {
			if slices.ContainsFunc(row, func(c v.Cube) bool { return c.Contains(uint64(to)) }) != want {
				t.Fatalf("%d -> %d: want %t, got row %v", from, to, want, row)
			}
		}
	}
}

func smtTestStep() (*Model, []Predicate) {
	m := &Model{Fields: []Field{{"a", "Bool"}, {"b", "Bool"}, {"k", "Kind"}}, Enums: map[string][]string{"Kind": {"A", "B", "C"}}}
	a, b, k := m.field(0), m.field(1), m.field(2)
	m.Permit = []*Expr{m.op("!=", "Bool", k, m.literal("Kind", 2), nil), m.boolean(true)}
	m.Next = [][]*Expr{{b, a, k}, {a, b, k}}
	return m, []Predicate{{Expr: a}, {Expr: m.op("==", "Bool", k, m.literal("Kind", 0), nil)}}
}

func TestHybridRejectsInconsistentSAT(t *testing.T) {
	m, active := smtTestStep()
	for _, tc := range []struct {
		what  string
		model []any
		calls int
	}{
		{"source", []any{true, true, int64(1)}, 1},
		{"permission", []any{false, true, int64(2)}, 1},
		{"enum", []any{false, true, int64(-1)}, 1},
		{"destination", []any{false, true, int64(1)}, 2}, // repeat a valid witness for its opposite sibling
	} {
		w := &v.Work{Limits: v.DefaultLimits()}
		post := smtPost(m, active, smtUniverse, w, func(context.Context, verify.Formula) smt.Result {
			return smt.Result{Status: smt.SAT, Model: tc.model}
		})
		row, err := post(context.Background(), 0, 0)
		if err == nil || err.Error() != "SMT_WITNESS_MISMATCH" || row != nil || w.Queries != tc.calls {
			t.Errorf("%s: row %v, error %v after %d queries", tc.what, row, err, w.Queries)
		}
	}
}

func TestHybridUnknownAndCuts(t *testing.T) {
	m, active := smtTestStep()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := &v.Work{Limits: v.Limits{Queries: 2}}
	reply := smt.Result{Status: smt.Unknown}
	post := smtPost(m, active, smtUniverse, w, func(context.Context, verify.Formula) smt.Result { return reply })
	if row, err := post(ctx, 2, 0); err != nil || !slices.Equal(row, []v.Cube{{Known: 2, Value: 2}}) || w.Queries != 1 {
		t.Fatalf("UNKNOWN must preserve both unframed alternatives: %v, %v, %d queries", row, err, w.Queries)
	}
	reply = smt.Result{Status: smt.SAT, Model: []any{false, false, int64(1)}}
	if row, err := post(ctx, 0, 0); !errors.Is(err, v.ErrLimit) || row != nil || w.Queries != 2 {
		t.Fatalf("partial row escaped query limit: %v, %v, %d queries", row, err, w.Queries)
	}
	if row, err := post(ctx, 1, 1); err != nil || !slices.Equal(row, []v.Cube{{Known: 3, Value: 1}}) || w.Queries != 2 {
		t.Fatalf("identity needs no query: %v, %v, %d queries", row, err, w.Queries)
	}
	w.Limits.Queries++
	post = smtPost(m, active, smtUniverse, w, func(context.Context, verify.Formula) smt.Result {
		cancel()
		return smt.Result{Status: smt.UNSAT}
	})
	if row, err := post(ctx, 0, 0); !errors.Is(err, context.Canceled) || row != nil || w.Queries != 3 {
		t.Fatalf("interrupted elimination: %v, %v, %d queries", row, err, w.Queries)
	}
}
