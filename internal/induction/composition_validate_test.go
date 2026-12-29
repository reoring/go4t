package induction

import (
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
	engine "github.com/reoring/go4t/verify/induction"
)

func checkedCompositionSource(t *testing.T, sys *System, source string) *types.Program {
	t.Helper()
	file, err := parser.Parse(source)
	if err != nil {
		t.Fatal(err)
	}
	file.Name = sys.ProofFile
	mods := slices.Clone(sys.Modules)
	entry := *mods[len(mods)-1]
	entry.Files = append(slices.Clip(entry.Files), file)
	mods[len(mods)-1] = &entry
	p, err := types.Check(mods)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestValidateCompositionBindsCheckedTheorems(t *testing.T) {
	// Use an identity transition so even the wrong goals, events and frames
	// can be proved. Some, None and head shadow prelude declarations.
	const model = `package split

type State = View{a: Bool, b: Bool, c: Bool}
type Event = Some | None
func initial() State { View(false, false, false) }
func step(s State, e Event) State { s }
func head(s State) Bool { true }
func right(s State) Bool { true }
func second(s State) Bool { true }
func helper(s State) Bool { true }
func safe(s State) Bool { true }
func edge(s State, e Event) Bool { true }
func otherEdge(s State, e Event) Bool { true }
`
	sys := proofSystem(t, map[string][]byte{"model.gt": []byte(model)}, "safe", "helper")
	plan := compositionPlan{Name: "Pair", Effect: "edge", Components: []component{
		{Name: "A", Owns: []string{"a"}, Events: []string{"Some"}, Guarantees: []string{"head"}, Assumes: []string{"right", "second"}},
		{Name: "B", Owns: []string{"b", "c"}, Events: []string{"None"}, Guarantees: []string{"right", "second"}},
	}}
	selected := []compositionHelper{
		{Owner: -1, Candidate: engine.Candidate{ID: "helper", Function: "helper"}},
		{Owner: 1, Candidate: engine.Candidate{ID: "b => c", If: []string{"b"}, Then: "c"}},
	}
	const source = `package split
func _composeRegion0(_composeState State) Bool { head(_composeState) && helper(_composeState) }
func _composeRegion1(_composeState State) Bool { right(_composeState) && helper(_composeState) && (!_composeState.b || _composeState.c) }
func _composeRegion2(_composeState State) Bool { second(_composeState) && helper(_composeState) && (!_composeState.b || _composeState.c) }

law _composeBase0() { _composeRegion0(initial()) } proof { refl }
law _composeStep0(_composeState State, _composeEvent Event)
  requires _composeRegion0(_composeState) && right(_composeState) && second(_composeState) {
  _composeRegion0(step(_composeState, _composeEvent))
} proof { match _composeEvent { Some => refl; None => refl } }
law _composeBase1() { _composeRegion1(initial()) } proof { refl }
law _composeStep1(_composeState State, _composeEvent Event) requires _composeRegion1(_composeState) {
  _composeRegion1(step(_composeState, _composeEvent))
} proof { match _composeEvent { Some => refl; None => refl } }
law _composeBase2() { _composeRegion2(initial()) } proof { refl }
law _composeStep2(_composeState State, _composeEvent Event) requires _composeRegion2(_composeState) {
  _composeRegion2(step(_composeState, _composeEvent))
} proof { match _composeEvent { Some => refl; None => refl } }

law _composeFrame0(_composeState State) {
  (step(_composeState, Some).b == _composeState.b) && (step(_composeState, Some).c == _composeState.c)
} proof { refl }
law _composeFrame1(_composeState State) { step(_composeState, None).a == _composeState.a } proof { refl }
law _composeGoal(_composeState State) requires _composeRegion0(_composeState) && _composeRegion1(_composeState) && _composeRegion2(_composeState) {
  safe(_composeState)
} proof { refl }
law _composeEffect(_composeState State, _composeEvent Event) requires _composeRegion0(_composeState) && _composeRegion1(_composeState) && _composeRegion2(_composeState) {
  edge(_composeState, _composeEvent)
} proof { match _composeEvent { Some => refl; None => refl } }
`
	control := checkedCompositionSource(t, sys, source)
	if err := validateComposition(sys, plan, selected, control); err != nil {
		t.Fatal(err)
	}
	if failures := laws.CheckProgram(control); len(failures) != 0 {
		t.Fatal(failures[0])
	}
	for _, tc := range []struct{ name, before, after string }{
		{"wrong goal", "safe(_composeState)", "right(_composeState)"},
		{"wrong guarantee", "head(_composeState)", "second(_composeState)"},
		{"missing shared helper", " && helper(_composeState)", ""},
		{"missing local helper", " && (!_composeState.b || _composeState.c)", ""},
		{"wrong base", "_composeRegion0(initial())", "_composeRegion1(initial())"},
		{"wrong region premise", "requires _composeRegion0", "requires _composeRegion1"},
		{"omitted assumption", " && right(_composeState)", ""},
		{"assumption order", "right(_composeState) && second(_composeState)", "second(_composeState) && right(_composeState)"},
		{"postcondition as premise", " && right(_composeState)", " && right(step(_composeState, _composeEvent))"},
		{"extra premise", "requires _composeRegion1", "requires safe(_composeState) && _composeRegion1"},
		{"fixed step event", "step(_composeState, _composeEvent)", "step(_composeState, Some)"},
		{"missing explicit event", "Some => refl; None => refl", "Some | None => refl"},
		{"wildcard", "None => refl", "_ => refl"},
		{"reordered events", "Some => refl; None => refl", "None => refl; Some => refl"},
		{"missing frame", "law _composeFrame1(_composeState State) { step(_composeState, None).a == _composeState.a } proof { refl }", ""},
		{"repeated field", "(step(_composeState, Some).c == _composeState.c)", "(step(_composeState, Some).b == _composeState.b)"},
		{"wrong frame event", "step(_composeState, None).a", "step(_composeState, Some).a"},
		{"conditional frame", "_composeFrame0(_composeState State)", "_composeFrame0(_composeState State) requires safe(_composeState)"},
		{"omitted region", " && _composeRegion1(_composeState)", ""},
		{"wrong edge", "edge(_composeState, _composeEvent)", "otherEdge(_composeState, _composeEvent)"},
		{"constant edge event", "edge(_composeState, _composeEvent)", "edge(_composeState, Some)"},
		{"implicit proof", "proof { refl }", ""},
		{"sample", "proof { refl }", "proof { sample(1) }"},
		{"sibling rewrite", "Some => refl", "Some => rewrite _composeBase0() { refl }"},
		{"extra declaration", "package split", "package split\nlaw extra() { true }"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			altered := strings.Replace(source, tc.before, tc.after, 1)
			if altered == source {
				t.Fatalf("mutation did not apply: %q", tc.before)
			}
			p := checkedCompositionSource(t, sys, altered)
			if tc.name == "wrong goal" {
				if failures := laws.CheckProgram(p); len(failures) != 0 {
					t.Fatalf("replacement theorem must be provable: %v", failures[0])
				}
			}
			if err := validateComposition(sys, plan, selected, p); err == nil {
				t.Fatal("accepted altered composition certificate")
			}
		})
	}
}
