package nativebind_test

import (
	"encoding/json"
	"errors"
	"go/token"
	"go/types"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/native"
	"github.com/reoring/go4t/internal/nativebind"
)

func rawDomainPlan(t types.Type, comparisons ...native.Comparison) *native.Plan {
	input := types.NewNamed(types.NewTypeName(token.NoPos, nil, "input", nil), t, nil)
	return &native.Plan{Ref: &native.Reference{Input: input, IntBits: 64}, Comparisons: comparisons}
}

func rejectDomain(t *testing.T, p *native.Plan, data []byte, want string) {
	t.Helper()
	_, err := nativebind.Domain(p, data, math.MaxUint64)
	if err == nil || errors.Is(err, nativebind.ErrLimit) || !strings.Contains(err.Error(), want) {
		t.Errorf("domain %q: want validation error containing %q, got %v", data, want, err)
	}
}

func TestRawDomainUsesSignatureOrderAndUnusedFields(t *testing.T) {
	reason := types.NewNamed(types.NewTypeName(token.NoPos, nil, "reason", nil), types.Typ[types.String], nil)
	p := rawDomainPlan(types.NewStruct([]*types.Var{
		types.NewField(token.NoPos, nil, "waiting", types.Typ[types.Bool], false),
		types.NewField(token.NoPos, nil, "failure", reason, false),
		types.NewField(token.NoPos, nil, "id", types.Typ[types.Uint64], false),
	}, nil), native.Comparison{Left: "x.failure", Literal: json.RawMessage(`""`)})
	p.Unused = []string{"x.id"}
	data := []byte(`{"x.id":[18446744073709551615],"x.failure":["","off\u006cine","other"]}`)
	got, err := nativebind.Domain(p, data, 6)
	want := native.Domain{Expected: 6, Axes: []native.Axis{
		{Path: "x.waiting", Values: []json.RawMessage{json.RawMessage("false"), json.RawMessage("true")}},
		{Path: "x.failure", Values: []json.RawMessage{json.RawMessage(`""`), json.RawMessage(`"offline"`), json.RawMessage(`"other"`)}},
		{Path: "x.id", Values: []json.RawMessage{json.RawMessage("18446744073709551615")}},
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("domain = %+v, %v; want %+v", got, err, want)
	}
	rejectDomain(t, p, nil, "x.failure")
	rejectDomain(t, p, []byte(`{"x.failure":["","offline"]}`), "x.id")
	rejectDomain(t, p, []byte(`{"x.waiting":[true],"x.id":[1],"x.failure":["","offline"]}`), "implicit")
}

func TestRawDomainStrictJSON(t *testing.T) {
	p := rawDomainPlan(types.Typ[types.String])
	for _, bad := range []string{
		``, `null`, `[]`, `{`, `{"x":["a"]} {}`, `{"x":["a",]}`,
		`{"x":null}`, `{"x":"a"}`, `{"x":[]}`, `{"x":[null]}`, `{"x":[true]}`,
		`{"x":[1]}`, `{"x":[["a"]]}`, `{"x":[{}]}`, `{"x":["\ud800"]}`,
		`{"x":["\ud800\u0041"]}`, `{"x":["\uDC00\uD800"]}`, `{"x":["` + "\xff" + `"]}`,
	} {
		rejectDomain(t, p, []byte(bad), "")
	}
	rejectDomain(t, p, []byte(`{"x":["a"],"X":["b"]}`), "unknown")
	rejectDomain(t, p, []byte(`{"x":["a"],"\u0078":["b"]}`), "duplicate")
	rejectDomain(t, p, []byte(`{"x":["a","\u0061"]}`), "duplicate")
	d, err := nativebind.Domain(p, []byte(`{"x":["\ud800\udc00","\\ud800","\ufeff","\ufffd"]}`), 4)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"\"\U00010000\"", `"\\ud800"`, `"\ufeff"`, "\"\ufffd\""} {
		if got := string(d.Axes[0].Values[i]); got != want {
			t.Errorf("raw scalar %d = %q, want %q", i, got, want)
		}
	}
}

func TestRawDomainIntegerBoundaries(t *testing.T) {
	for _, tc := range []struct {
		kind             types.BasicKind
		bits             int
		valid, low, high string
	}{
		{types.Int8, 64, "-128,127", "-129", "128"},
		{types.Uint8, 64, "0,255", "-1", "256"},
		{types.Int16, 64, "-32768,32767", "-32769", "32768"},
		{types.Uint16, 64, "0,65535", "-1", "65536"},
		{types.Int32, 64, "-2147483648,2147483647", "-2147483649", "2147483648"},
		{types.Uint32, 64, "0,4294967295", "-1", "4294967296"},
		{types.Int64, 32, "-9223372036854775808,9223372036854775807", "-9223372036854775809", "9223372036854775808"},
		{types.Uint64, 32, "18446744073709551614,18446744073709551615", "-1", "18446744073709551616"},
		{types.Int, 32, "-2147483648,2147483647", "-2147483649", "2147483648"},
		{types.Uint, 32, "0,4294967295", "-1", "4294967296"},
		{types.Int, 64, "-9223372036854775808,9223372036854775807", "-9223372036854775809", "9223372036854775808"},
		{types.Uint, 64, "0,18446744073709551615", "-1", "18446744073709551616"},
	} {
		t.Run(types.Typ[tc.kind].Name()+"/"+strconv.Itoa(tc.bits), func(t *testing.T) {
			p := rawDomainPlan(types.Typ[tc.kind])
			p.Ref.IntBits = tc.bits
			got, err := nativebind.Domain(p, []byte(`{"x":[`+tc.valid+`]}`), 2)
			if err != nil {
				t.Fatal(err)
			}
			values, err := json.Marshal(got.Axes[0].Values)
			if err != nil || string(values) != "["+tc.valid+"]" {
				t.Fatalf("lossy representation: %s, %v", values, err)
			}
			for _, bad := range []string{tc.low, tc.high} {
				rejectDomain(t, p, []byte(`{"x":[`+bad+`]}`), "x[0]")
			}
		})
	}
	p := rawDomainPlan(types.Typ[types.Int])
	for _, bad := range []string{`1.0`, `1e2`, `"1"`, `null`, `true`} {
		rejectDomain(t, p, []byte(`{"x":[`+bad+`]}`), "x[0]")
	}
	rejectDomain(t, p, []byte(`{"x":[0,-0]}`), "duplicate")
}

func TestRawDomainLiteralClasses(t *testing.T) {
	p := rawDomainPlan(types.Typ[types.String],
		native.Comparison{Left: "x", Literal: json.RawMessage(`"ready"`)},
		native.Comparison{Left: "x", Literal: json.RawMessage(`"g\u006fne"`)},
		native.Comparison{Left: "x", Literal: json.RawMessage(`"gone"`)})
	rejectDomain(t, p, []byte(`{"x":["ready","other"]}`), "missing compared literal")
	rejectDomain(t, p, []byte(`{"x":["ready","gone"]}`), "other")
	if _, err := nativebind.Domain(p, []byte(`{"x":["ready","gone","unseen"]}`), 3); err != nil {
		t.Fatal(err)
	}
	p = rawDomainPlan(types.Typ[types.Uint64], native.Comparison{Left: "x", Literal: json.RawMessage("9007199254740993")})
	rejectDomain(t, p, []byte(`{"x":[0,9007199254740992]}`), "missing compared literal")
	rejectDomain(t, p, []byte(`{"x":[9007199254740993]}`), "other")
}

func TestRawDomainFieldEqualityWitnesses(t *testing.T) {
	pair := func(k types.BasicKind) *native.Plan {
		return rawDomainPlan(types.NewStruct([]*types.Var{
			types.NewField(token.NoPos, nil, "head", types.Typ[k], false),
			types.NewField(token.NoPos, nil, "retired", types.Typ[k], false),
		}, nil), native.Comparison{Left: "x.head", Right: "x.retired"})
	}
	p := pair(types.String)
	rejectDomain(t, p, []byte(`{"x.head":["a","b","c"],"x.retired":["","a","b"]}`), "empty string")
	rejectDomain(t, p, []byte(`{"x.head":["","a","b"],"x.retired":["","a"]}`), "two distinct")
	rejectDomain(t, p, []byte(`{"x.head":["","a","b"],"x.retired":["","c","d"]}`), "equal and unequal")
	if _, err := nativebind.Domain(p, []byte(`{"x.head":["","a","b"],"x.retired":["","a","c"]}`), 9); err != nil {
		t.Fatal(err)
	}
	p = pair(types.Int)
	rejectDomain(t, p, []byte(`{"x.head":[1],"x.retired":[1]}`), "equal and unequal")
	rejectDomain(t, p, []byte(`{"x.head":[1,2],"x.retired":[3,4]}`), "equal and unequal")
	if _, err := nativebind.Domain(p, []byte(`{"x.head":[0],"x.retired":[-0,1]}`), 2); err != nil {
		t.Fatal(err)
	}
}

func TestRawDomainProductLimits(t *testing.T) {
	p := rawDomainPlan(types.Typ[types.Bool],
		native.Comparison{Left: "x", Literal: json.RawMessage("false")},
		native.Comparison{Left: "x", Literal: json.RawMessage("true")})
	got, err := nativebind.Domain(p, nil, 2)
	if err != nil || got.Expected != 2 || got.Axes[0].Path != "x" {
		t.Fatalf("implicit Boolean domain: %+v, %v", got, err)
	}
	rejectDomain(t, p, []byte{}, "JSON")
	for _, limit := range []uint64{0, 1} {
		if _, err := nativebind.Domain(p, nil, limit); !errors.Is(err, nativebind.ErrLimit) {
			t.Errorf("limit %d: got %v, want ErrLimit", limit, err)
		}
	}
	fields := make([]*types.Var, 64)
	for i := range fields {
		fields[i] = types.NewField(token.NoPos, nil, "b"+strconv.Itoa(i), types.Typ[types.Bool], false)
	}
	p = rawDomainPlan(types.NewStruct(fields[:63], nil))
	got, err = nativebind.Domain(p, nil, 1<<63)
	if err != nil || got.Expected != 1<<63 {
		t.Fatalf("large exact product: %d, %v", got.Expected, err)
	}
	p = rawDomainPlan(types.NewStruct(fields, nil))
	if _, err := nativebind.Domain(p, nil, math.MaxUint64); !errors.Is(err, nativebind.ErrLimit) {
		t.Fatalf("overflow: got %v, want ErrLimit", err)
	}
}
