package freshness

import (
	"strings"
	"testing"
)

func TestStabilityDeadline(t *testing.T) {
	p, err := Parse(clockPolicy + `//go4t:stable due under timePasses
//go4t:stable !due under timePasses`)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Stable) != 2 {
		t.Fatalf("expected both polarities, got %+v", p.Stable)
	}
	batch := p.prove(p.Stable)
	for i, o := range p.Stable {
		law, err := Prove(p, o)
		result := batch[o]
		if result.law != law || (result.err == nil) != (err == nil) || err != nil && result.err.Error() != err.Error() {
			t.Fatalf("%s: batch changed standalone proof: %v\n%s", o.Fact, result.err, result.law)
		}
		if (err == nil) != (i == 0) {
			t.Fatalf("%s under %s: %v\n%s", o.Fact, o.Under, err, law)
		}
		if err != nil && !strings.Contains(err.Error(), "auto: could not prove") {
			t.Fatalf("expected a proof failure, not %v", err)
		}
		// The returned text must be a standalone law with the same verdict,
		// including when the last line of the policy is a directive comment.
		if _, again := Parse(p.Source + "\n" + law); law == "" || (again == nil) != (err == nil) || err != nil && again.Error() != err.Error() {
			t.Fatalf("returned law did not reproduce the result: %v\n%s", again, law)
		}
	}
}

func TestStabilityNonClockFacts(t *testing.T) {
	p, err := Parse(`package access
type World = {granted: Bool, uid: String}
func grant(w World) Bool { w.granted }
func owned(w World) Bool { w.uid == "mine" }
func same(old World, next World) Bool { next.granted == old.granted && next.uid == old.uid }
func refresh(old World, next World) Bool { next.uid == old.uid }
func replace(old World, next World) Bool { next.granted == old.granted }
//go4t:observe granted grant
//go4t:observe isOwner owned
//go4t:require open grant
//go4t:require open owned
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, under     string
		negated, stable bool
	}{
		{"grant", "same", false, true}, {"grant", "same", true, true},
		{"grant", "refresh", false, false}, {"grant", "refresh", true, false},
		{"owned", "refresh", false, true}, {"owned", "replace", false, false},
	} {
		o := Obligation{Fact: Fact{Name: tc.name, Negated: tc.negated}, Under: tc.under}
		law, err := Prove(p, o)
		if (err == nil) != tc.stable {
			t.Errorf("%s under %s: want stable=%v, got %v\n%s", o.Fact, o.Under, tc.stable, err, law)
		}
	}
}

func TestStabilityCannotCapturePolicyNames(t *testing.T) {
	p, err := Parse(clockPolicy + `alias Snapshot = World
func old(w Snapshot) Bool { due(w) }
func next(a World, b World) Bool { timePasses(a, b) }
law _go4tStable() { true }
//go4t:stable old under next
`)
	if err != nil {
		t.Fatal(err)
	}
	if law, err := Prove(p, p.Stable[0]); err != nil {
		t.Fatalf("valid source names were captured: %v\n%s", err, law)
	}
	for _, o := range []Obligation{
		{Fact: Fact{Name: "due(_old) || due"}, Under: "timePasses"},
		{Fact: Fact{Name: "due"}, Under: "timePasses(_old, _next) || timePasses"},
	} {
		if law, err := Prove(p, o); err == nil || law != "" {
			t.Errorf("interpolated a non-identifier: %v\n%s", err, law)
		}
	}
}

func TestStabilityRejectsVacuousPremise(t *testing.T) {
	p, err := Parse(clockPolicy + `func impossible(old World, next World) Bool { !due(old) }
//go4t:stable due under impossible
`)
	if err != nil {
		t.Fatal(err)
	}
	law, err := Prove(p, p.Stable[0])
	if err == nil || !strings.Contains(err.Error(), "requires can never hold") || law == "" {
		t.Fatalf("expected the checker's impossible-premise diagnostic: %v\n%s", err, law)
	}
}
