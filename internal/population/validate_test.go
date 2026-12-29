package population

import (
	"strings"
	"testing"

	"github.com/reoring/go4t/laws"
	engine "github.com/reoring/go4t/verify/population"
)

func TestPopulationCertificateBinding(t *testing.T) {
	// Identical signatures and trivial predicates keep the mutations typed.
	// head is the model declaration, not the function from the prelude.
	const model = `package binding
//go4t:population Binding
//go4t:shared Bool
//go4t:participant Bool
//go4t:transition step
//go4t:pair head
//go4t:effect allowed
type Event = Start | Stop
func initialShared() Bool { false }
func initialWorker() Bool { false }
func step(g Bool, a Bool, e Event) (Bool, Bool) { (g, a) }
func head(g Bool, a Bool, b Bool) Bool { true }
func other(g Bool, a Bool, b Bool) Bool { true }
func helper(g Bool, a Bool, b Bool) Bool { true }
func allowed(g Bool, a Bool, e Event) Bool { true }
law ambient() { true } proof { refl }
`
	s, err := Load(Request{Files: map[string][]byte{"model.gt": []byte(model)}, Name: "Binding", Candidates: []string{"helper"}})
	if err != nil {
		t.Fatal(err)
	}
	selected := []engine.Helper{{Function: "helper", Arity: 2}}
	const aux = `law _pop9Aux() { true } proof { refl }`
	const signature = `law _pop9Safety(shape List[Pop9W], todo List[Pop9Action])`
	const goal = `_pop9History(todo, _pop9Idle(shape), _pop9G0())`
	// Deliberately supply no induction. The subject must bind even though
	// the checker cannot prove it by refl; no such bytes may be published.
	prefix := strings.ReplaceAll(statements(s, selected), "proof { auto }", "proof { refl }")
	source := prefix + "\n" + aux + "\n" + signature + " { " + goal + " } proof { refl }\n"
	cert, err := validate(s, selected, source)
	if err == nil || !strings.Contains(err.Error(), "law _pop9Safety") || cert.Checks != 1 || len(cert.Source) != 0 {
		t.Fatalf("expected an unproved history goal, got %+v, %v", cert, err)
	}

	for _, tc := range []struct{ name, from, to string }{
		{"swapped target", "head(_pop9g,", "other(_pop9g,"},
		{"missing helper", " && helper(_pop9g, _pop9a, _pop9b)", ""},
		{"wrong step", "step(_pop9g, _pop9a,", "step(_pop9a, _pop9g,"},
		{"one direction", "_pop9P2(g, b, a)", "_pop9P2(g, a, b)"},
		{"stuttering scheduler", "_pop9Prepend(a, _pop9Advance(tail, g, q, e))", "Pop9World(g, xs, true)"},
		{"unchecked final state", "Nil => _pop9All(g, xs)", "Nil => true"},
		{"unchecked effects", "w.allowed && ", ""},
		{"guarded role", "requires _pop9One(g, a)", "requires _pop9One(g, a) && g"},
		{"missing inline proof", aux, "law _pop9Aux() { true }"},
		{"hidden declaration", aux, "func _pop9Decoy() Bool { true }\n" + aux},
		{"shadow", aux, "law _pop9Aux(_pop9History Bool) { true } proof { refl }"},
		{"shadow parameter", aux, "law _pop9Aux(xs List[Bool]) { true } proof { match xs { Nil => refl; Cons(_, xs) => refl } }"},
		{"ambient rewrite", aux, "law _pop9Aux() { true } proof { rewrite ambient() { refl } }"},
		{"guarded goal", signature, signature + " requires true"},
		{"alias substitution", signature, strings.Replace(signature, "Pop9W", "Bool", 1)},
		{"fixed schedule", goal, "_pop9History(Nil, _pop9Idle(shape), _pop9G0())"},
		{"equation", goal, goal + " == true"},
		{"forged goal", goal, "_pop9One(_pop9G0(), _pop9W0())"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			altered := strings.Replace(source, tc.from, tc.to, 1)
			file, p, err := compile(s, altered)
			if err != nil {
				t.Fatalf("mutation must type-check: %v", err)
			}
			if tc.name == "forged goal" {
				if failures := laws.CheckProgram(p); len(failures) != 0 {
					t.Fatalf("the substitute must be independently provable: %v", failures[0])
				}
			}
			if _, err := bindCertificate(s, selected, file, p); err == nil {
				t.Fatal("accepted a different population statement or dependency")
			}
		})
	}

	for _, tc := range []struct{ name, from, to string }{
		{"sample", goal + " } proof { refl }", goal + " } proof { sample(1) }"},
		{"cycle", aux, `law _pop9Aux() { true } proof { rewrite _pop9Back() { refl } }
law _pop9Back() { true } proof { rewrite _pop9Aux() { refl } }`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cert, err := validate(s, selected, strings.Replace(source, tc.from, tc.to, 1))
			if err == nil || !strings.Contains(err.Error(), tc.name) || len(cert.Source) != 0 {
				t.Fatalf("expected %s rejection, got %+v, %v", tc.name, cert, err)
			}
		})
	}
}
