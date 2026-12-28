package nativebind_test

import (
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/native"
	"github.com/reoring/go4t/internal/nativebind"
)

func TestProjectionUsesRawScopeOnly(t *testing.T) {
	ref := bindingRef(t, "(raw observation) bool { return raw.ready }")
	p := boolPlan(ref, "")
	p.Projection = []contract.Projection{
		{ID: "phase", Stage: "choose", Fact: "ready", Expect: "(x).phase==ph.Ready"},
		{ID: "same", Stage: "choose", Preserve: "!x.ready || x.head == x.retired"},
	}
	if err := nativebind.Bind(p); err != nil {
		t.Fatal(err)
	}
	if len(p.Imports) != 0 || p.ProbeImports["ph"] != "fixture/phase" || p.Projection[0].Expect != "x.phase == ph.Ready" || !slices.Contains(p.Unused, "x.phase") || !slices.Contains(p.Unused, "x.head") {
		t.Fatalf("observation changed a candidate dependency or was not bound: %+v", p)
	}
	want := []native.Comparison{{Left: "x.phase", Literal: []byte(`"ready"`)}, {Left: "x.head", Right: "x.retired"}}
	if !reflect.DeepEqual(p.Comparisons, want) {
		t.Fatalf("coverage comparisons: %+v", p.Comparisons)
	}
	const partial = `{"x.phase":["ready","other"],"x.head":["","a"],"x.retired":["","a","b"],"x.payload":[""],"x.n":[0],"x.unused":[0]}`
	rejectDomain(t, p, []byte(partial), "two distinct")
	rejectDomain(t, p, []byte(strings.Replace(partial, `"ready"`, `"other2"`, 1)), "missing compared literal")
	for _, q := range []contract.Projection{
		{Stage: "Choose", Preserve: "true"},
		{Stage: "choose", Fact: "Ready", Expect: "true"},
		{Stage: "choose", Fact: "ready", Preserve: "true"},
		{Stage: "choose", Fact: "ready"},
		{Stage: "choose", Preserve: "ready"},
		{Stage: "choose", Preserve: "x.phase"},
		{Stage: "choose", Preserve: "bool(x.ready)"},
		{Stage: "choose", Preserve: "func() bool { return true }()"},
		{Stage: "choose", Preserve: "x.ready; panic(0)"},
	} {
		q.ID = "invalid"
		p := boolPlan(ref, "")
		p.Projection = []contract.Projection{q}
		if err := nativebind.Bind(p); err == nil || !strings.Contains(err.Error(), q.ID) {
			t.Errorf("projection %+v: %v", q, err)
		}
	}
}

func TestProjectionBudget(t *testing.T) {
	p := &native.Plan{Stages: []native.Stage{{Alias: "next", Axes: make([]string, 14)}}}
	check := func(n uint64, limited bool) {
		t.Helper()
		err := nativebind.CheckProjectionBudget(p, n)
		if limited && !errors.Is(err, nativebind.ErrLimit) || !limited && err != nil {
			t.Fatalf("claims=%d inputs=%d: limited=%t, got %v", len(p.Projection), n, limited, err)
		}
	}
	check(math.MaxUint64, false)
	p.Projection = make([]contract.Projection, 65)
	check(1, true)
	p.Projection = p.Projection[:64]
	check(250_000, false)
	check(250_001, true)
	check(math.MaxUint64, true)
	for i := range p.Projection {
		p.Projection[i] = contract.Projection{Stage: "next", Preserve: "true"}
	}
	check(15_625, false)
	check(15_626, true)
	p.Projection = p.Projection[:1]
	check(16_000_000, false) // stage rows, not raw inputs, bound this table
	p.Stages[0].Axes = make([]string, 64)
	check(1, true)
}
