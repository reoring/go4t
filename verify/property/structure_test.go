package property_test

import (
	"context"
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/rt/testrt"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/property"
)

func sample[T any](t *testing.T, c property.Codec[T], index int64) T {
	t.Helper()
	tape := decision.Generate(seed, nil)
	got, err := c.Draw(tape, seed, index)
	if err != nil {
		t.Fatal(err)
	}
	if err := tape.Finish(); err != nil {
		t.Fatal(err)
	}
	if !c.Equal(got, decode(t, c, tape.Entries())) || !c.Equal(got, decode(t, c, pack(t, c, got))) {
		t.Fatalf("reconstruction changed sample %d: %+v", index, got)
	}
	return got
}

func TestScalarBoundaries(t *testing.T) {
	for _, offset := range []int64{0, 3} {
		for i := range int64(32) {
			if x := sample(t, property.Int("id", offset), i); x != testrt.SampleInt(int64(seed), i, offset).(int64) {
				t.Fatalf("Int[%d,%d] = %d", offset, i, x)
			}
			if x := sample(t, property.Float("reading", offset), i); !testrt.SampleFloatEqual(x, testrt.SampleFloat(int64(seed), i, offset)).(bool) {
				t.Fatalf("Float[%d,%d] = %x", offset, i, math.Float64bits(x))
			}
			if x := sample(t, property.String("label", offset), i); x != testrt.SampleString(int64(seed), i, offset).(string) {
				t.Fatalf("String[%d,%d] = %q", offset, i, x)
			}
			if x := sample(t, property.Bool("active", offset), i); x != (testrt.SampleChoice(int64(seed), i, offset, int64(2)).(int64) == 0) {
				t.Fatalf("Bool[%d,%d] = %v", offset, i, x)
			}
		}
	}
	c := property.String("bytes", 0)
	x := "\xff\x00日本語" + strings.Repeat("a", 244)
	if decode(t, c, pack(t, c, x)) != x {
		t.Fatal("changed binary string")
	}
	if _, err := c.Pack(x + "a"); err == nil {
		t.Fatal("oversized input truncated")
	}
}

func TestStructuralDomains(t *testing.T) {
	type route string
	routes := property.Enum[route]("route", 0, "local", "regional", "overseas")
	for i, expected := range []route{"local", "regional", "overseas"} {
		if got := sample(t, routes, int64(i)); got != expected {
			t.Fatalf("route %d: %s", i, got)
		}
	}
	tape := decision.Strict(pack(t, routes, "local"))
	if _, err := property.Enum("route", 0, "local", "overseas", "regional").Draw(tape, seed, 0); !errors.Is(err, decision.ErrDrift) {
		t.Fatalf("reordered constructors: %v", err)
	}
	tags := property.Map("tags", 1, 3, func(o int64) property.Codec[string] { return property.String("key", o) }, func(o int64) property.Codec[float64] { return property.Float("value", o) })
	m := map[string]float64{"b": math.Copysign(0, -1), "a": math.Float64frombits(0x7ff8000000000042)}
	packed := pack(t, tags, m)
	if !reflect.DeepEqual(packed, pack(t, tags, map[string]float64{"a": m["a"], "b": m["b"]})) || !tags.Equal(m, decode(t, tags, packed)) {
		t.Fatal("unstable map order or bit loss")
	}
	ids := property.List("ids", 0, 3, id)
	tooLong := pack(t, ids, []int64{1, 2, 3})
	short := property.List("ids", 0, 2, id)
	if _, err := short.Draw(decision.Strict(tooLong), 0, 0); !errors.Is(err, decision.ErrDrift) {
		t.Fatalf("changed list bound: %v", err)
	}
	tooLong[0].Kind = pack(t, short, []int64{})[0].Kind
	if _, err := short.Draw(decision.Strict(tooLong), 0, 0); !errors.Is(err, decision.ErrDrift) {
		t.Fatalf("invalid list length: %v", err)
	}
	tree := property.Tree("tree", 0, 3, id)
	for i := range int64(12) {
		if got := sample(t, ids, i); i < 4 && len(got) != int(i) || len(got) > 3 {
			t.Fatalf("list length %d at %d", len(got), i)
		}
		if got := sample(t, tree, i); i < 2 && (got == nil) != (i == 0) {
			t.Fatalf("tree constructor %d: %+v", i, got)
		}
		if got := sample(t, tags, i); len(got) > 3 {
			t.Fatalf("unbounded map: %+v", got)
		}
	}
	if _, err := ids.Pack([]int64{1, 2, 3, 4}); err == nil {
		t.Fatal("oversized list accepted")
	}
	leaf := property.Tree("tree", 0, 0, id)
	if _, err := leaf.Pack(&property.Node[int64]{Value: 9}); err == nil {
		t.Fatal("node outside depth bound")
	}
	if _, err := leaf.Draw(decision.Strict(pack(t, tree, nil)), 0, 0); !errors.Is(err, decision.ErrDrift) {
		t.Fatalf("stale tree alphabet: %v", err)
	}
}

func id(offset int64) property.Codec[int64] { return property.Int("id", offset) }

func checkIDs(_ context.Context, ids []int64) (verify.Assessment, error) {
	a := verify.Assessment{Subject: "int32", Protocol: "id-roundtrip", Outcome: verify.Passed}
	if len(ids) == 0 {
		a.Outcome = verify.Invalid
	}
	for _, x := range ids {
		if int64(int32(x)) != x {
			a.Outcome = verify.Failed
			a.Failure = verify.FailureID{Domain: "store", Property: "roundtrip", Kind: "above", Field: "id"}
			if x < 0 {
				a.Failure.Kind = "below"
			}
			break
		}
	}
	return a, nil
}

func TestListStrictOrder(t *testing.T) {
	s := property.ListStrategy(property.IntStrategy(), id(0).Equal)
	// Opposite signs are incomparable under IntStrategy. A later field
	// must not order such a pair, or three values can form a cycle.
	a, b, c := []int64{-2, 0}, []int64{2, 1}, []int64{-1, 2}
	if s.Smaller(a, b) || s.Smaller(b, c) || !s.Smaller(c, a) {
		t.Fatal("list ordering skipped an incomparable element")
	}
}

func TestListPreservesFailure(t *testing.T) {
	p := property.Property[[]int64]{Subject: "int32", Protocol: "id-roundtrip", Codec: property.List("ids", 0, 3, id), Strategy: property.ListStrategy[int64](nil, nil), Check: checkIDs}
	input := pack(t, p.Codec, []int64{math.MinInt64, math.MaxInt64})
	r, err := property.Run(context.Background(), p, property.Options{Regressions: [][]decision.Choice{input}, ShrinkBudget: 10})
	if err != nil || !r.Minimal || r.Failure.Kind != "below" || !slices.Equal(decode(t, p.Codec, r.Choices), []int64{math.MinInt64}) {
		t.Fatalf("different overflow replaced failure: %+v, %v", r, err)
	}
	p.Strategy = property.ListStrategy(property.IntStrategy(), id(0).Equal)
	input = pack(t, p.Codec, []int64{0, math.MaxInt32 + 2, 1})
	r, err = property.Run(context.Background(), p, property.Options{Regressions: [][]decision.Choice{input}, ShrinkBudget: 100})
	if err != nil || !r.Minimal || r.Failure.Kind != "above" || !slices.Equal(decode(t, p.Codec, r.Choices), []int64{math.MaxInt32 + 1}) {
		t.Fatalf("element reduction: %+v, %v", r, err)
	}
}

func TestTreePreservesFailure(t *testing.T) {
	type node = property.Node[int64]
	p := property.Property[*node]{Subject: "int32", Protocol: "id-roundtrip", Codec: property.Tree("tree", 0, 3, id), Strategy: property.TreeStrategy[int64]()}
	p.Check = func(ctx context.Context, n *node) (verify.Assessment, error) {
		var ids []int64
		var visit func(*node)
		visit = func(n *node) {
			if n != nil {
				ids = append(ids, n.Value)
				visit(n.Left)
				visit(n.Right)
			}
		}
		visit(n)
		return checkIDs(ctx, ids)
	}
	tree := &node{Left: &node{Value: math.MaxInt64}, Right: &node{Value: math.MinInt64}}
	r, err := property.Run(context.Background(), p, property.Options{Regressions: [][]decision.Choice{pack(t, p.Codec, tree)}, ShrinkBudget: 8})
	if err != nil || !r.Minimal || !reflect.DeepEqual(decode(t, p.Codec, r.Choices), tree.Left) {
		t.Fatalf("expected overflowing left leaf: %+v, %v", r, err)
	}
}
