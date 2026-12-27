package finite_test

import (
	"bytes"
	"encoding/json"
	"math"
	"reflect"
	"testing"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/finite"
	"github.com/reoring/go4t/verify/finite/testdata/legacy"
)

// The Go tuple mirror is a record with positional F0, F1, ... fields.
type pair struct {
	F0 int64
	F1 string
}

type oldPair struct {
	F1 string
	F0 int64
}

type record struct {
	Data  pair
	Ready bool
}

type oldRecord struct {
	Ready bool
	Data  oldPair
}

func TestNestedRecordsAndTuples(t *testing.T) {
	d := verify.Domain{Ints: []int64{math.MinInt64, math.MaxInt64}, Strings: []string{"", "x"}}
	original := func(x oldRecord, invert bool) oldRecord {
		x.Ready = x.Ready != invert
		return x
	}
	generated := func(x record, invert bool) record {
		if invert {
			x.Ready = !x.Ready
		}
		return x
	}
	if r := finite.Compare(original, generated, d); r.Verdict != verify.Exhaustive || r.Checked != 16 {
		t.Fatalf("matching product: %+v", r)
	}
	r := finite.Compare(original, func(x record, invert bool) record {
		x = generated(x, invert)
		if x.Data.F1 == "x" && invert {
			x.Data.F0++
		}
		return x
	}, d)
	first := record{Data: pair{math.MinInt64, "x"}}
	want := oldRecord{true, oldPair{"x", math.MinInt64}}
	got := record{pair{math.MinInt64 + 1, "x"}, true}
	if r.Verdict != verify.Counterexample || r.Checked != 6 || !reflect.DeepEqual(r.Inputs, []any{first, true}) || r.Want != want || r.Got != got {
		t.Fatalf("wrong first difference: %+v", r)
	}
}

type event interface{ isEvent() }
type wait struct{}
type closeEvent struct{}
type update struct{ Payload record }
type wrapped struct{ Next event }

func (wait) isEvent()       {}
func (closeEvent) isEvent() {}
func (update) isEvent()     {}
func (wrapped) isEvent()    {}

func identity(e event) event { return e }

func TestDistinctNullaryWitnesses(t *testing.T) {
	d := verify.Domain{Variants: map[string][]any{"event": {wait{}, closeEvent{}}}}
	r := finite.Compare(identity, func(event) event { return closeEvent{} }, d)
	var out bytes.Buffer
	if err := finite.Encode(json.NewEncoder(&out), r); err != nil {
		t.Fatal(err)
	}
	var decoded struct{ Want, Got map[string]string }
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil || decoded.Want["$type"] != "wait" || decoded.Got["$type"] != "closeEvent" {
		t.Fatalf("lost constructor identity: %s (%v)", out.String(), err)
	}
}

func TestPayloadSum(t *testing.T) {
	d := verify.Domain{
		Ints:     []int64{3, 7},
		Strings:  []string{"a", "b"},
		Variants: map[string][]any{"event": {wait{}, closeEvent{}, update{}}},
	}
	// Two nullary cases plus a product of three two-valued fields.
	if r := finite.Compare(identity, identity, d); r.Verdict != verify.Exhaustive || r.Checked != 10 {
		t.Fatalf("sum: %+v", r)
	}
	r := finite.Compare(identity, func(e event) event { return closeEvent{} }, d)
	if r.Verdict != verify.Counterexample || r.Checked != 1 || r.Want != (wait{}) || r.Got != (closeEvent{}) {
		t.Fatalf("constructor identity lost: %+v", r)
	}
	r = finite.Compare(identity, func(e event) event {
		if u, ok := e.(update); ok && u.Payload.Ready {
			u.Payload.Data.F1 = "changed"
			return u
		}
		return e
	}, d)
	want := update{record{pair{3, "a"}, true}}
	got := update{record{pair{3, "changed"}, true}}
	if r.Verdict != verify.Counterexample || r.Checked != 4 || !reflect.DeepEqual(r.Inputs, []any{want}) || r.Want != want || r.Got != got {
		t.Fatalf("wrong payload witness: %+v", r)
	}
}

func TestInvalidSumDomainsCannotHideBehindLimit(t *testing.T) {
	for _, variants := range [][]any{
		nil,
		{wait{}, nil},
		{wait{}, &closeEvent{}},
		{wait{}, wait{}},
		{wait{}, pair{}},
		{wait{}, wrapped{}}, // recursive
		{wait{}, update{}},  // missing int64/string domains
		{wait{}, update{Payload: record{Ready: true}}},
	} {
		d := verify.Domain{Limit: 1, Variants: map[string][]any{"event": variants}}
		if r := finite.Compare(identity, identity, d); r.Verdict != verify.Unsupported || r.Checked != 0 {
			t.Errorf("accepted invalid variants %v: %+v", variants, r)
		}
	}
	d := verify.Domain{Variants: map[string][]any{"event": {wait{}}}}
	if r := finite.Compare(identity, func(event) event { return nil }, d); r.Verdict != verify.Unsupported {
		t.Fatalf("nil is not a sum constructor: %+v", r)
	}
}

type Command interface{ isCommand() }
type Stop struct{}
type Retry struct {
	Ready bool
	Count int64
}

func (Stop) isCommand()  {}
func (Retry) isCommand() {}

func TestSeparateSealedSums(t *testing.T) {
	d := verify.Domain{
		Ints: []int64{-1, 1},
		Variants: map[string][]any{
			"Command":          {Stop{}, Retry{}},
			"original.Command": {legacy.Stop{}, legacy.Retry{}},
		},
	}
	original := func(c legacy.Command) legacy.Command {
		if x, ok := c.(legacy.Retry); ok && x.Ready {
			x.Count++
			return x
		}
		return c
	}
	generated := func(c Command) Command {
		if x, ok := c.(Retry); ok && x.Ready {
			x.Count++
			return x
		}
		return c
	}
	if r := finite.Compare(original, generated, d); r.Verdict != verify.Exhaustive || r.Checked != 5 {
		t.Fatalf("mismatched sealed sums: %+v", r)
	}
	r := finite.Compare(original, func(c Command) Command { return c }, d)
	if r.Verdict != verify.Counterexample || r.Checked != 4 || r.Want != (legacy.Retry{Ready: true, Count: 0}) || r.Got != (Retry{true, -1}) {
		t.Fatalf("wrong cross-package witness: %+v", r)
	}
	delete(d.Variants, "original.Command")
	if r := finite.Compare(original, generated, d); r.Verdict != verify.Unsupported {
		t.Fatalf("accepted incompatible private markers without exemplars: %+v", r)
	}
	for _, bad := range [][]any{
		{legacy.Stop{}},
		{legacy.Retry{}, legacy.Stop{}},
		{legacy.Stop{}, Retry{}},
		{legacy.Stop{}, legacy.Retry{Ready: true}},
	} {
		d.Variants["original.Command"] = bad
		if r := finite.Compare(original, generated, d); r.Verdict != verify.Unsupported || r.Checked != 0 {
			t.Errorf("accepted original variants %v: %+v", bad, r)
		}
	}
}

func BenchmarkCompare(b *testing.B) {
	d := verify.Domain{Ints: []int64{-1, 0, 1}, Strings: []string{"", "a"}}
	original := func(o oldRecord, flag bool) bool { return o.Ready && (flag || o.Data.F0 > 0) }
	generated := func(o record, flag bool) bool { return (o.Data.F0 > 0 || flag) && o.Ready }
	b.ReportAllocs()
	for range b.N {
		if r := finite.Compare(original, generated, d); r.Verdict != verify.Exhaustive || r.Checked != 24 {
			b.Fatal(r)
		}
	}
}
