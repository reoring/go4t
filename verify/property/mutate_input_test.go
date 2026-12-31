package property_test

import (
	"math"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/property"
)

func TestMutateInputScalarNeighbors(t *testing.T) {
	const lo, hi = math.MinInt64, math.MaxInt64
	ints := property.Int("offset", 0)
	for _, tc := range []struct {
		x    int64
		want []int64
	}{
		{0, []int64{-1, 1, lo, hi}},
		{lo, []int64{lo + 1, hi}},
		{hi, []int64{hi - 1, lo}},
	} {
		seen := make(map[int64]bool)
		for seed := range uint64(64) {
			got, ok := property.MutateInput(ints, tc.x, seed)
			if !ok || !slices.Contains(tc.want, got) {
				t.Fatalf("%d at seed %d: unexpected neighbor %d (%t)", tc.x, seed, got, ok)
			}
			seen[got] = true
		}
		if len(seen) != len(tc.want) {
			t.Fatalf("%d: got %v, want neighbors %v", tc.x, seen, tc.want)
		}
	}
	for _, x := range []bool{true, false} {
		if got, ok := property.MutateInput(property.Bool("on", 0), x, 0); !ok || got == x {
			t.Fatalf("Bool %t: %t (%t)", x, got, ok)
		}
	}
}

func TestMutateInputListBounds(t *testing.T) {
	c := property.List("ids", 0, 2, id)
	if x, ok := property.MutateInput(c, nil, 0); !ok || !slices.Equal(x, []int64{0}) {
		t.Fatalf("empty list: %v (%t)", x, ok)
	}
	parent := []int64{-3, -1}
	var deleted, replaced bool
	for seed := range uint64(32) {
		x, ok := property.MutateInput(c, parent, seed)
		if !ok || c.Equal(parent, x) || !c.Equal(x, decode(t, c, pack(t, c, x))) {
			t.Fatalf("seed %d: unrepeatable list edit %v (%t)", seed, x, ok)
		}
		switch {
		case len(x) == 1 && slices.Contains(parent, x[0]):
			deleted = true
		case len(x) == 2 && (x[0] == parent[0] || x[1] == parent[1]):
			replaced = true
		default:
			t.Fatalf("expected one bounded edit: %v", x)
		}
		x[0] = 99
		if !slices.Equal(parent, []int64{-3, -1}) {
			t.Fatalf("mutated parent: %v", parent)
		}
	}
	if !deleted || !replaced {
		t.Fatalf("full list: deletion=%t replacement=%t", deleted, replaced)
	}
}

func TestMutateInputNestedRecords(t *testing.T) {
	// Private fields, a nested list, and bitwise equality rule out reflection
	// or a generic JSON round trip as substitutes for the codec.
	type row struct {
		item order
		data []float64
	}
	c := property.List("rows", 0, 2, func(o int64) property.Codec[row] {
		data := property.List("data", o, 2, func(k int64) property.Codec[float64] { return property.Float("value", k) })
		return property.Record(checkout().Codec, data,
			func(v order, xs []float64) row { return row{v, xs} },
			func(r row) (order, []float64) { return r.item, r.data })
	})
	parent := []row{{order{42, true}, []float64{math.Float64frombits(0x7ff8000000000042), math.Copysign(0, -1)}}, {order{-2, false}, nil}}
	original := pack(t, c, parent)
	seen := make(map[string]bool)
	for seed := range uint64(64) {
		x, ok := property.MutateInput(c, parent, seed)
		y, again := property.MutateInput(c, parent, seed)
		if !ok || !again || !c.Equal(x, y) || c.Equal(x, parent) {
			t.Fatalf("seed %d: %v (%t) vs %v (%t)", seed, x, ok, y, again)
		}
		packed := pack(t, c, x)
		if len(packed) != len(original) || !c.Equal(x, decode(t, c, packed)) {
			t.Fatalf("seed %d: changed shape or payload: %v", seed, packed)
		}
		changes := 0
		for i, draw := range packed {
			if draw.Value != original[i].Value {
				seen[draw.Site] = true
				changes++
			}
		}
		if changes != 1 {
			t.Fatalf("seed %d changed %d fields", seed, changes)
		}
		x[0].data[0] = 0
	}
	if !seen["member"] || !seen["units"] || !seen["value"] || len(seen) != 3 || !c.Equal(parent, decode(t, c, original)) {
		t.Fatalf("edits=%v parent=%v", seen, parent)
	}
}

func TestMutateInputBoundedShapeFallback(t *testing.T) {
	// A tag change leaves an unused payload. The value is still editable.
	tree := property.Tree("tree", 0, 1, id)
	leaf := &property.Node[int64]{Value: 7}
	for seed := range uint64(8) {
		x, ok := property.MutateInput(tree, leaf, seed)
		if !ok || x == nil || x.Value == 7 || x.Left != nil || x.Right != nil {
			t.Fatalf("seed %d: lost leaf payload or changed shape: %+v (%t)", seed, x, ok)
		}
	}

	// The inverse change would require inventing a missing payload at
	// every position. Do not replay a long list once per failed edit.
	forest := property.List("forest", 0, 64, func(o int64) property.Codec[*property.Node[int64]] {
		return property.Tree("root", o, 1, id)
	})
	draw, calls := forest.Draw, 0
	forest.Draw = func(tape *decision.Tape, seed, index int64) ([]*property.Node[int64], error) {
		calls++
		return draw(tape, seed, index)
	}
	if _, ok := property.MutateInput(forest, make([]*property.Node[int64], 64), 1); ok || calls > 1+8 {
		t.Fatalf("fabricated a payload or exceeded the edit budget: ok=%t draws=%d", ok, calls)
	}
}

func TestMutateInputRequiresReversibleCodec(t *testing.T) {
	if _, ok := property.MutateInput(property.Constant(5), 5, 0); ok {
		t.Fatal("mutated a constant")
	}
	if _, ok := property.MutateInput(property.Enum("tag", 0, "only"), "only", 0); ok {
		t.Fatal("invented a constructor")
	}
	for _, mode := range []string{"missing encoder", "wrong parent", "lossy child", "unused suffix"} {
		c := property.Bool("flag", 0)
		encode := c.Encode
		switch mode {
		case "missing encoder":
			c.Encode = nil
		case "wrong parent":
			c.Encode = func(tape *decision.Tape, x bool) error { return encode(tape, !x) }
		case "lossy child":
			c.Encode = func(tape *decision.Tape, _ bool) error { return encode(tape, false) }
		case "unused suffix":
			c.Encode = func(tape *decision.Tape, x bool) error {
				if err := encode(tape, x); err != nil {
					return err
				}
				return encode(tape, x)
			}
		}
		if _, ok := property.MutateInput(c, false, 0); ok {
			t.Fatalf("accepted %s", mode)
		}
	}
}
