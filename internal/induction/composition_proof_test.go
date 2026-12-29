package induction

import (
	"fmt"
	"strings"
	"testing"
)

func TestCompositionUnconditionalFrame(t *testing.T) {
	const model = `package replicas
//go4t:composition Pair
//go4t:component Left
//go4t:owns a
//go4t:events Some
//go4t:guarantee left
//go4t:component Right
//go4t:owns b
//go4t:events None
//go4t:guarantee right
//go4t:assume left

type State = View{a: Bool, b: Bool}
type Event = Some | None
func initial() State { View(false, false) }
func step(s State, e Event) State {
  match e {
    Some => s{b: s.b}
    None => s
  }
}
func left(s State) Bool { !s.a }
func right(s State) Bool { !s.b }
func safe(s State) Bool { left(s) && right(s) }
func _composeRegion0(s State) Bool { false }
`
	for _, tc := range []struct{ name, write, frame, right string }{
		{"no-op", "s.b", "PROVED", "PROVED"},
		// The peer's assumption rules out a change, but a frame has no premise.
		{"unreachable write", "s.b || s.a", "UNKNOWN", "PROVED"},
		{"foreign step", "true", "UNKNOWN", "UNKNOWN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string][]byte{"model.gt": []byte(strings.Replace(model, "b: s.b", "b: "+tc.write, 1))}
			sys := proofSystem(t, files, "safe")
			plan, err := resolveComposition(sys, "Pair")
			if err != nil {
				t.Fatal(err)
			}
			a := certifyComposition(sys, plan, nil, "pair")
			p := a.Proof
			if p.Subject != sys.Subject || p.Region != "pair" || p.Base != "PROVED" || p.Consequence != "PROVED" || p.Preservation != tc.frame {
				t.Fatalf("wrong aggregate: %+v", a)
			}
			var frame, right string
			for _, o := range a.Obligations {
				switch {
				case o.Kind == "frame" && o.Component == "Left" && o.Event == "Some":
					frame = o.Status
				case o.Kind == "preservation" && o.Component == "Right" && o.Predicate == "right":
					right = o.Status
				case o.Status != "PROVED":
					t.Fatalf("unrelated obligation failed: %+v", o)
				}
			}
			if frame != tc.frame || right != tc.right {
				t.Fatalf("lost writer or affected predicate: %+v", a.Obligations)
			}
			if tc.frame == "PROVED" {
				files[sys.ProofFile] = p.Source
				proofSystem(t, files, "safe")
			} else if p.Source != nil || p.Reason == "" {
				t.Fatalf("incomplete certificate: %+v", p)
			}
		})
	}
}

func TestCompositionPreservesBoundedObligation(t *testing.T) {
	var model strings.Builder
	model.WriteString(`package budget
//go4t:composition One
//go4t:component Writer
//go4t:owns flag
//go4t:events Tick
//go4t:guarantee work13 raised

type State = {flag: Bool}
type Event = Tick
func initial() State { State(false) }
func step(s State, e Event) State { s }
func raised(s State) Bool { s.flag }
func work0(s State) Bool { true }
`)
	for i := 1; i <= 13; i++ {
		fmt.Fprintf(&model, "func work%d(s State) Bool { work%d(s) && work%d(s) }\n", i, i-1, i-1)
	}
	sys := proofSystem(t, map[string][]byte{"model.gt": []byte(model.String())}, "raised")
	plan, err := resolveComposition(sys, "One")
	if err != nil {
		t.Fatal(err)
	}
	a := certifyComposition(sys, plan, nil, "bounded")
	if a.Proof.Base != "BOUNDED" || a.Proof.Source != nil || !strings.Contains(a.Proof.Reason, "step limit") {
		t.Fatalf("stuck base masked exhaustion: %+v", a)
	}
	var work, raised string
	for _, o := range a.Obligations {
		if o.Kind == "base" {
			switch o.Predicate {
			case "work13":
				work = o.Status
			case "raised":
				raised = o.Status
			}
		}
	}
	if work != "BOUNDED" || raised != "UNKNOWN" {
		t.Fatalf("lost distinct base outcomes: %+v", a.Obligations)
	}
}
