package discovery

import (
	"context"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/symbolic"
	v "github.com/reoring/go4t/verify/discovery"
)

const differentialSource = `package transfer
type Phase = Idle | Open | Closed deriving Eq, Ord
type Event = Send | Wait
type State = Frame{left: Int, phase: Phase, right: Int, ready: Bool}
func initial() State { Frame{left: 4, phase: Open, right: 3, ready: true} }
func step(s State, e Event) State { s }
func allow(s State, e Event) Bool {
  match e { Send => s.ready && s.phase == Open; Wait => s.left < 5 }
}
`

func differentialLoad(t *testing.T, source, allowed string) v.Schema {
	t.Helper()
	m, err := symbolic.LoadTransitions(context.Background(), map[string][]byte{"transfer.gt": []byte(source)}, "test", allowed)
	if err != nil {
		t.Fatal(err)
	}
	return schema(m)
}

func TestDifferentialNamedTransfer(t *testing.T) {
	reordered := strings.NewReplacer(
		"Idle | Open | Closed", "Closed | Idle | Open",
		"Send | Wait", "Wait | Send",
		"left: Int, phase: Phase, right: Int, ready: Bool", "ready: Bool, right: Int, phase: Phase, left: Int",
	).Replace(differentialSource)
	from := differentialLoad(t, differentialSource, "allow")
	to := differentialLoad(t, reordered, "allow")
	old := v.Law{Kind: v.Guarded, Level: -1,
		Terms: []v.Term{{Field: 0, Coefficient: 2}, {Field: 2, Coefficient: -3}},
		Guard: []v.Literal{{Field: 1, Value: 1}, {Field: 3, Value: 1}}}
	want := v.Law{Kind: v.Guarded, Level: -1,
		Terms: []v.Term{{Field: 1, Coefficient: -3}, {Field: 3, Coefficient: 2}},
		Guard: []v.Literal{{Field: 0, Value: 1}, {Field: 2, Value: 2}}}
	got, err := compare(context.Background(), from, to, old, func(_ context.Context, l v.Law) (bool, *witness, error) {
		if !reflect.DeepEqual(l, want) {
			t.Fatalf("wrong translated claim: %+v", l)
		}
		return true, nil, nil
	})
	if err != nil || got.Status != "PRESERVED" || got.Level != "PRESERVED" || got.Transition != "PRESERVED" || !reflect.DeepEqual(got.Law, want) {
		t.Fatalf("reordered schema: %+v, %v", got, err)
	}
	if old.Terms[0].Field != 0 || old.Guard[0].Value != 1 || old.Guard[0].Field != 1 {
		t.Fatal("transport mutated the baseline")
	}
}

func differentialIncomparable(t *testing.T, from, to v.Schema) {
	t.Helper()
	l := v.Law{Kind: v.Conservation, Terms: []v.Term{{Field: 0, Coefficient: 1}}}
	got, err := compare(context.Background(), from, to, l, func(context.Context, v.Law) (bool, *witness, error) {
		t.Fatal("assessed a law across incompatible schemas")
		return false, nil, nil
	})
	if err != nil || got.Status != "INCOMPARABLE" || got.Witness != nil {
		t.Fatalf("incompatible schemas: %+v, %v", got, err)
	}
}

func TestDifferentialRefusalChanges(t *testing.T) {
	from := differentialLoad(t, differentialSource, "allow")
	total := differentialLoad(t, differentialSource, "")
	if total.Permit != "" {
		t.Fatal("unrestricted model has a refusal fingerprint")
	}
	differentialIncomparable(t, from, total)
	for _, changed := range []string{
		strings.Replace(differentialSource, "== Open", "== Closed", 1),
		strings.Replace(differentialSource, "s.left < 5", "s.right < 5", 1),
		strings.NewReplacer("Send =>", "Wait =>", "Wait =>", "Send =>").Replace(differentialSource),
	} {
		differentialIncomparable(t, from, differentialLoad(t, changed, "allow"))
	}
	// Reversing declaration order keeps the ordinal of Open but changes the
	// set of constructors that compare less than it.
	ordered := strings.Replace(differentialSource, "== Open", "< Open", 1)
	reversed := strings.Replace(ordered, "Idle | Open | Closed", "Closed | Open | Idle", 1)
	differentialIncomparable(t, differentialLoad(t, ordered, "allow"), differentialLoad(t, reversed, "allow"))
}

func TestDifferentialSchemaDomain(t *testing.T) {
	fresh := func() v.Schema {
		return v.Schema{Fields: []v.Field{{Name: "x", Type: "Int"}, {Name: "phase", Type: "Phase"}},
			Enums: map[string][]string{"Phase": {"On", "Off"}, "Event": {"Run", "Stop"}}, Events: []string{"Run", "Stop"}}
	}
	for _, tc := range []struct {
		name    string
		invalid bool
		edit    func(*v.Schema)
	}{
		{"renamed field", false, func(s *v.Schema) { s.Fields[1].Name = "mode" }},
		{"retyped field", false, func(s *v.Schema) { s.Fields[1].Type = "Bool" }},
		{"renamed event", false, func(s *v.Schema) { s.Events[1], s.Enums["Event"][1] = "Quit", "Quit" }},
		{"renamed constructor", false, func(s *v.Schema) { s.Enums["Phase"][0] = "Ready" }},
		{"duplicate field", true, func(s *v.Schema) { s.Fields[1].Name = "x" }},
		{"duplicate event", true, func(s *v.Schema) { s.Events[1], s.Enums["Event"][1] = "Run", "Run" }},
		{"duplicate constructor", true, func(s *v.Schema) { s.Enums["Phase"][1] = "On" }},
		{"empty name", true, func(s *v.Schema) { s.Enums["Phase"][0] = "" }},
		{"empty enum", true, func(s *v.Schema) { s.Enums["Phase"] = nil }},
		{"missing enum", true, func(s *v.Schema) { delete(s.Enums, "Phase") }},
		{"shadowed Bool", true, func(s *v.Schema) { s.Enums["Bool"] = []string{"Yes", "No"} }},
		{"conflicting event ordinals", true, func(s *v.Schema) { slices.Reverse(s.Enums["Event"]) }},
		{"unbound restriction", true, func(s *v.Schema) { s.Allowed = "allow" }},
		{"unexpected fingerprint", true, func(s *v.Schema) { s.Permit = strings.Repeat("a", 64) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := fresh()
			tc.edit(&bad)
			differentialIncomparable(t, fresh(), bad)
			differentialIncomparable(t, bad, fresh())
			if tc.invalid {
				differentialIncomparable(t, bad, bad)
			}
		})
	}
}

func TestDifferentialChangedStart(t *testing.T) {
	from := v.Schema{Fields: []v.Field{{Name: "n", Type: "Int"}, {Name: "ready", Type: "Bool"}}, Events: []string{"Send", "Wait"}}
	to := from
	to.Events = []string{"Wait", "Send"}
	initial := &witness{Events: []string{}, After: math.MinInt64}
	step := &witness{Events: []string{"Wait"}, Before: math.MinInt64, After: 0}
	for _, tc := range []struct {
		kind       string
		proved     bool
		bad        *witness
		transition string
		calls      int
	}{
		{v.Conservation, true, nil, "PRESERVED", 2},
		{v.Modular, false, step, "LOST", 2},
		{v.Balance, false, nil, "UNKNOWN", 2},
		{v.Affine, false, nil, "UNKNOWN", 1},
		{v.Guarded, false, nil, "UNKNOWN", 1},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			old := v.Law{Kind: tc.kind, Terms: []v.Term{{Field: 0, Coefficient: 1}}}
			switch tc.kind {
			case v.Modular:
				old.Terms[0].Coefficient = math.MinInt64
			case v.Balance:
				old.Flow = []int64{-4, 5}
			case v.Guarded:
				old.Guard = []v.Literal{{Field: 1, Value: 1}}
			}
			calls := 0
			got, err := compare(context.Background(), from, to, old, func(_ context.Context, l v.Law) (bool, *witness, error) {
				calls++
				if tc.kind == v.Balance && !slices.Equal(l.Flow, []int64{5, -4}) {
					t.Fatalf("lost the signed event map: %v", l.Flow)
				}
				if calls == 1 {
					if l.Level != old.Level {
						t.Fatal("refitted the baseline before checking it")
					}
					return false, initial, nil
				}
				if l.Level != initial.After {
					t.Fatalf("step check at level %d, want %d", l.Level, initial.After)
				}
				return tc.proved, tc.bad, nil
			})
			if err != nil || got.Status != "LOST" || got.Level != "LOST" || got.Transition != tc.transition || got.Witness != initial || got.Law.Level != old.Level || calls != tc.calls {
				t.Fatalf("shifted start: %+v, %d assessments, %v", got, calls, err)
			}
		})
	}
}

func TestDifferentialRequiresEvidence(t *testing.T) {
	s := v.Schema{Fields: []v.Field{{Name: "x", Type: "Int"}}, Events: []string{"Tick"}}
	l := v.Law{Kind: v.Conservation, Terms: []v.Term{{Field: 0, Coefficient: 1}}}
	bad := &witness{Events: []string{"Tick"}, After: 1}
	for _, tc := range []struct {
		bad                       *witness
		err                       error
		status, level, transition string
	}{
		{nil, nil, "UNKNOWN", "UNKNOWN", "UNKNOWN"},
		{nil, v.ErrLimit, "UNKNOWN", "UNKNOWN", "UNKNOWN"},
		{bad, nil, "LOST", "PRESERVED", "LOST"},
	} {
		got, err := compare(context.Background(), s, s, l, func(context.Context, v.Law) (bool, *witness, error) {
			return false, tc.bad, tc.err
		})
		if err != tc.err || got.Status != tc.status || got.Level != tc.level || got.Transition != tc.transition || got.Witness != tc.bad {
			t.Fatalf("assessment %+v: %+v, %v", tc, got, err)
		}
	}
}
