package induction

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/verify"
	engine "github.com/reoring/go4t/verify/induction"
)

const eligibilityModel = `package gate
type State = View{ready: Bool}
type Event = None | Some
func initial() State { View(false) }
func step(s State, e Event) State { s }
func safe(s State) Bool { !s.ready }
`

func TestTransitionProfile(t *testing.T) {
	load := func(source string, aux ...string) (*System, error) {
		return Load(map[string][]byte{"model.gt": []byte(source)}, "safe", aux, "compiler")
	}
	sys, err := load(eligibilityModel)
	if err != nil || !slices.Equal(sys.Events, []string{"None", "Some"}) || sys.Constructor != "View" {
		t.Fatalf("source names changed: %+v, %v", sys, err)
	}
	for _, tc := range []struct{ old, replace string }{
		{"package gate", "package gate\nimport \"other\""},
		{"None | Some", "None | Some(Bool)"},
		{"func initial()", "func initial(b Bool)"},
		{"step(s State, e Event)", "step(s State, e State)"},
		{"!s.ready", "loop(s) }\nfunc loop(s State) Bool { loop(s)"},
		{"!s.ready", "id(s.ready) }\nfunc id[T](b T) T { b"},
		{"!s.ready", "!s.ready }\nlaw sampled(b Bool) { b == b } proof { sample(3)"},
	} {
		if _, err := load(strings.Replace(eligibilityModel, tc.old, tc.replace, 1)); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%q: expected profile rejection, got %v", tc.replace, err)
		}
	}
	for _, names := range [][]string{{"absent"}, {"safe"}, {"_private"}, {"helper", "helper"}, {"invalid"}} {
		if _, err := load(eligibilityModel+`func _private(s State) Bool { true }
func helper(s State) Bool { true }
func invalid(s State) Bool { invalid(s) }`, names...); !errors.Is(err, ErrUnsupported) {
			t.Errorf("accepted ineligible candidates %v: %v", names, err)
		}
	}
	if _, err := load(eligibilityModel + "law wrong() { true == false }\n"); err == nil || !strings.Contains(err.Error(), "wrong") {
		t.Fatalf("ignored invalid source proof: %v", err)
	}
}

func TestInductionWitnessIsNotAPath(t *testing.T) {
	w := &engine.StepWitness{Event: "Send", Failed: "safe"}
	r := Report{Target: "safe", Alphabet: []string{"Send"}, Observation: &engine.Observation{Selection: engine.Selection{Witness: w}}}
	for _, reach := range []*verify.Report{
		nil,
		{Verdict: verify.Counterexample, Events: []string{}},
		{Verdict: verify.Counterexample, Events: []string{"Other"}},
		{Verdict: verify.Exhaustive},
		{Verdict: verify.Tested},
	} {
		r.Reachability = reach
		if result := r.diagnose(); result.Verdict != verify.Unknown || result.Events != nil {
			t.Fatalf("invented a reachable failure or a proof: %+v", result)
		}
	}
}
