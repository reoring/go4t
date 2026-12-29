package induction

import (
	"strings"
	"testing"

	engine "github.com/reoring/go4t/verify/induction"
)

func TestCertificateRejectsChangedObligations(t *testing.T) {
	// All predicates hold at the initial state and the transition is the
	// identity. A different, perfectly provable theorem must still fail.
	const model = `package test

type State = {a: Bool, b: Bool, c: Bool}
type Event = Open | Close
func initial() State { State(false, false, false) }
func step(s State, e Event) State { s }
func safe(s State) Bool { !s.a }
func other(s State) Bool { true }
func helper(s State) Bool { !s.b }
`
	sys := proofSystem(t, map[string][]byte{"model.gt": []byte(model)}, "safe", "helper")
	selected := []engine.Candidate{
		{ID: "helper", Function: "helper"},
		{ID: "a => c", If: []string{"a"}, Then: "c"},
	}
	c := newCertificate(sys, selected)
	source := string(c.source())
	var original Proof
	c.check([]byte(source), &original)
	if !original.Complete() {
		t.Fatalf("invalid control: %+v", original)
	}
	state, event := c.state, c.event
	for _, tc := range []struct{ name, before, after string }{
		{"target", "safe(" + state + ")", "other(" + state + ")"},
		{"consequence", "{ safe(" + state + ") }", "{ other(" + state + ") }"},
		{"candidate", "helper(" + state + ")", "other(" + state + ")"},
		{"projection", state + ".c", state + ".b"},
		{"base", c.region + "(initial())", "other(initial())"},
		{"antecedent", "requires " + c.region, "requires other"},
		{"extra premise", "requires " + c.region, "requires other(" + state + ") requires " + c.region},
		{"transition", "step(" + state + ", " + event + ")", state},
		{"single event", "step(" + state + ", " + event + ")", "step(" + state + ", Open)"},
		{"wildcard", "Close => refl", "_ => refl"},
		{"omitted event", "Close => refl", ""},
		{"swapped events", "Open => refl\n    Close => refl", "Close => refl\n    Open => refl"},
		{"sample", "proof { refl }", "proof { sample(1) }"},
		{"sibling", "Open => refl", "Open => rewrite " + c.names[0] + "() { refl }"},
		{"unchecked helper", "package test", "package test\nlaw extra() { true }"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			altered := strings.Replace(source, tc.before, tc.after, 1)
			if altered == source {
				t.Fatalf("mutation did not apply: %q", tc.before)
			}
			var p Proof
			c.check([]byte(altered), &p)
			if p.Complete() || len(p.Source) != 0 || p.Reason == "" {
				t.Fatalf("accepted altered certificate: %+v", p)
			}
		})
	}
	// A previously sound explicit match has to fail ordinary type checking
	// when the model gains an event, even if step ignores the event entirely.
	changed := strings.Replace(model, "Open | Close", "Open | Close | Delay", 1)
	files := map[string][]byte{"model.gt": []byte(changed), sys.ProofFile: original.Source}
	if _, err := Load(files, "safe", nil, "test"); err == nil || !strings.Contains(err.Error(), "Delay") {
		t.Fatalf("old proof still covers the extended alphabet: %v", err)
	}
}
