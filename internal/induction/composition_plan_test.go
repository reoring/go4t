package induction

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

const compositionPlanModel = `package gate

type State = {left: Bool, ready: Bool, right: Bool}
type Event = Some | None | Tick
alias Snapshot = State
alias Trigger = Event
alias Verdict = Bool
func initial() State { State(false, false, false) }
func step(s State, e Event) State { s }
func safe(s State) Bool { !s.left && !s.right }
func head(s Snapshot) Verdict { !s.left }
func readySafe(s State) Bool { !s.ready }
func rightSafe(s State) Bool { !s.right }
func safeStep(s Snapshot, e Trigger) Verdict { safe(step(s, e)) }
func note() String { "//go4t:events Unknown" }
`

const compositionPlanFile = `package gate
//go4t:composition Pair
//go4t:effect safeStep
//go4t:component Left
//go4t:owns ready left
//go4t:events Tick Some
//go4t:guarantee head readySafe
//go4t:assume rightSafe
//go4t:reads right
//go4t:component Right
//go4t:owns right
//go4t:events None
//go4t:guarantee rightSafe
//go4t:assume readySafe head
//go4t:reads left ready
`

func compositionPlanSystem(t *testing.T, model, plan string) *System {
	t.Helper()
	return proofSystem(t, map[string][]byte{"model.gt": []byte(model), "plan.gt": []byte(plan)}, "safe")
}

func TestResolveComposition(t *testing.T) {
	sys := compositionPlanSystem(t, compositionPlanModel, compositionPlanFile)
	got, err := resolveComposition(sys, "Pair")
	want := compositionPlan{Name: "Pair", Effect: "safeStep", Components: []component{
		{Name: "Left", Owns: []string{"ready", "left"}, Events: []string{"Tick", "Some"}, Guarantees: []string{"head", "readySafe"}, Assumes: []string{"rightSafe"}, Reads: []string{"right"}},
		{Name: "Right", Owns: []string{"right"}, Events: []string{"None"}, Guarantees: []string{"rightSafe"}, Assumes: []string{"readySafe", "head"}, Reads: []string{"left", "ready"}},
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("ordered plan with mutual guarantees and shadowed prelude names: %+v, %v", got, err)
	}
	if _, err := resolveComposition(sys, "Other"); err == nil || !strings.Contains(err.Error(), "Other") {
		t.Fatalf("wrong plan name: %v", err)
	}
	const solo = `package gate
//go4t:composition Solo
//go4t:component Both
//go4t:owns ready left right
//go4t:events None Some Tick
//go4t:guarantee safe
`
	plan, err := resolveComposition(compositionPlanSystem(t, compositionPlanModel, solo), "Solo")
	if err != nil || plan.Effect != "" || len(plan.Components) != 1 || len(plan.Components[0].Assumes) != 0 {
		t.Fatalf("target as the only guarantee without an effect or assumptions: %+v, %v", plan, err)
	}
}

func TestRejectCompositionDirectives(t *testing.T) {
	for _, tc := range []struct{ old, replacement, want string }{
		{"gate\n//go4t:", "gate //go4t:", "standalone"},
		{"composition Pair", "composition Pair extra", "composition"},
		{"composition Pair", "composition Pair\n//go4t:composition Other", "duplicate"},
		{"component Left", "component Left!", "component"},
		{"component Right", "component Left", "duplicate component"},
		{"component Right", "component Empty\n//go4t:component Right", "requires owns"},
		{"//go4t:guarantee rightSafe", "", "requires owns"},
		{"owns ready left", "owns", "invalid"},
		{"owns ready left", "owns ready\n//go4t:owns left", "duplicate"},
		{"events Tick Some", "event Tick Some", "unknown"},
		{"events Tick Some", "events Some", "missing owner"},
		{"events Tick Some", "events Tick Other", "unknown event"},
		{"events None", "events None Some", "duplicate owners"},
		{"owns ready left", "owns left", "missing owner"},
		{"owns right", "owns right ready", "duplicate owners"},
		{"guarantee head readySafe", "guarantee head rightSafe", "duplicate providers"},
		{"guarantee head readySafe", "guarantee head readySafe typo", "typo"},
		{"assume rightSafe", "assume safe", "no provider"},
		{"assume rightSafe", "assume head", "another component"},
		{"assume rightSafe", "assume rightSafe rightSafe", "duplicate"},
		{"reads right", "reads ready", "another component"},
		{"reads right", "reads absent", "no provider"},
	} {
		plan := strings.Replace(compositionPlanFile, tc.old, tc.replacement, 1)
		_, err := resolveComposition(compositionPlanSystem(t, compositionPlanModel, plan), "Pair")
		if err == nil || errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: expected invalid plan (%s), got %v", tc.replacement, tc.want, err)
		}
	}
	model := compositionPlanModel + "//go4t:composition Pair\n"
	plan := strings.Replace(compositionPlanFile, "//go4t:composition Pair\n", "", 1)
	if _, err := resolveComposition(compositionPlanSystem(t, model, plan), "Pair"); err == nil || !strings.Contains(err.Error(), "model.gt") {
		t.Fatalf("directives split across files: %v", err)
	}
}

func TestCompositionPredicateProfile(t *testing.T) {
	const extra = `
func _private(s State) Bool { true }
func wrongEdge(s State, e State) Bool { true }
func loop(s State) Bool { loop(s) }
func recursiveEdge(s State, e Event) Bool { loop(s) }
func recursiveGuard(s State) Bool { loop(s) }
`
	for _, tc := range []struct {
		old, replacement, want string
		unsupported            bool
	}{
		{"head readySafe", "head readySafe _private", "public function", false},
		{"head readySafe", "head readySafe safeStep", "(State) Bool", false},
		{"effect safeStep", "effect wrongEdge", "(State, Event) Bool", false},
		{"effect safeStep", "effect recursiveEdge", "recursive", true},
		{"head readySafe", "head readySafe recursiveGuard", "recursive", true},
	} {
		plan := strings.Replace(compositionPlanFile, tc.old, tc.replacement, 1)
		_, err := resolveComposition(compositionPlanSystem(t, compositionPlanModel+extra, plan), "Pair")
		if err == nil || errors.Is(err, ErrUnsupported) != tc.unsupported || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: expected %q (unsupported=%t), got %v", tc.replacement, tc.want, tc.unsupported, err)
		}
	}
}
