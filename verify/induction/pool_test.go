package induction_test

import (
	"strconv"
	"testing"

	"github.com/reoring/go4t/verify/induction"
)

func TestPoolDeclarationOrder(t *testing.T) {
	pool, err := induction.Pool([]string{"hint"}, []string{"z", "a", "m"}, true)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ id, expression string }{
		{"hint", "hint(s)"},
		{"z => a", "(!s.z || s.a)"},
		{"z => m", "(!s.z || s.m)"},
		{"a => z", "(!s.a || s.z)"},
		{"a => m", "(!s.a || s.m)"},
		{"m => z", "(!s.m || s.z)"},
		{"m => a", "(!s.m || s.a)"},
		{"z && a => m", "(!s.z || !s.a || s.m)"},
		{"z && m => a", "(!s.z || !s.m || s.a)"},
		{"a && m => z", "(!s.a || !s.m || s.z)"},
	}
	if len(pool) != len(want) {
		t.Fatalf("unexpected templates: %+v", pool)
	}
	for i, c := range pool {
		if c.ID != want[i].id || c.Expression("s") != want[i].expression {
			t.Errorf("candidate %d = %+v, want %v", i, c, want[i])
		}
	}
}

func TestPoolNeverTruncates(t *testing.T) {
	names := make([]string, induction.MaxCandidates+1)
	for i := range names {
		names[i] = "h" + strconv.Itoa(i)
	}
	// Eight fields contribute 56 single and 168 double antecedents.
	fields := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	exact := induction.MaxCandidates - 224
	pool, err := induction.Pool(names[:exact], fields, true)
	if err != nil || len(pool) != induction.MaxCandidates || pool[len(pool)-1].ID != "g && h => f" {
		t.Fatalf("exact cap: %d candidates, %v", len(pool), err)
	}
	for _, tc := range []struct {
		explicit, fields []string
		automatic        bool
	}{
		{names[:exact+1], fields, true},
		{nil, append(fields, "i"), true},
		{nil, names, true},
		{names, nil, false},
	} {
		if got, err := induction.Pool(tc.explicit, tc.fields, tc.automatic); err == nil || got != nil {
			t.Fatalf("over-cap pool returned %d candidates, %v", len(got), err)
		}
	}
	if got, err := induction.Pool([]string{"explicit"}, names, false); err != nil || len(got) != 1 || got[0].Function != "explicit" {
		t.Fatalf("disabled templates should not affect explicit selection: %+v, %v", got, err)
	}
}
