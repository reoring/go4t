package induction

import (
	"fmt"
	"os"
	"strings"
	"testing"

	engine "github.com/reoring/go4t/verify/induction"
)

func proofFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("../../cmd/go4t/testdata/induction/" + name + ".gt")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func proofSystem(t *testing.T, files map[string][]byte, target string, candidates ...string) *System {
	t.Helper()
	sys, err := Load(files, target, candidates, "test")
	if err != nil {
		t.Fatal(err)
	}
	return sys
}

func TestCertifyDelivery(t *testing.T) {
	model := proofFixture(t, "delivery")
	const helper = `package delivery
func pendingIsFenced(s State) Bool { !s.closed || !s.pending || s.invalidated }
`
	files := map[string][]byte{"delivery.gt": []byte(model), "helper.gt": []byte(helper)}
	sys := proofSystem(t, files, "safe", "pendingIsFenced")
	if p := Certify(sys, nil, "direct"); p.Base != "PROVED" || p.Preservation != "UNKNOWN" || p.Consequence != "PROVED" || len(p.Source) != 0 || p.Reason == "" {
		t.Fatalf("noninductive safety predicate: %+v", p)
	}
	selected := []engine.Candidate{{ID: "pendingIsFenced", Function: "pendingIsFenced"}}
	p := Certify(sys, selected, "explicit")
	if !p.Complete() || p.Subject != sys.Subject || p.Region != "explicit" || p.Reason != "" || p.Branches == 0 || p.Checks == 0 {
		t.Fatalf("strengthened proof: %+v", p)
	}
	if len(sys.Modules[len(sys.Modules)-1].Files) != 2 || sys.Program.Laws[newCertificate(sys, selected).names[0]] != nil {
		t.Fatal("the generated declarations escaped into the original system")
	}
	files[sys.ProofFile] = p.Source
	proofSystem(t, files, "safe") // ordinary recheck of all files, not a stored verdict
	delete(files, sys.ProofFile)
	files["delivery.gt"] = []byte(strings.Replace(model, "invalidated: s.pending", "invalidated: false", 1))
	broken := proofSystem(t, files, "safe", "pendingIsFenced")
	if p := Certify(broken, selected, "bad-fence"); p.Base != "PROVED" || p.Preservation != "UNKNOWN" || len(p.Source) != 0 {
		t.Fatalf("candidate was assumed rather than preserved: %+v", p)
	}
}

func TestCertifyTemplateAfterFieldReordering(t *testing.T) {
	model := proofFixture(t, "delivery")
	for _, reorder := range []bool{false, true} {
		id := "closed && pending => invalidated"
		if reorder {
			model = strings.NewReplacer(
				"{closed: Bool, pending: Bool, invalidated: Bool, visible: Bool}", "Packet{visible: Bool, invalidated: Bool, pending: Bool, closed: Bool}",
				"State(false, false, false, false)", "Packet(false, false, false, false)",
				"Reopen", "Some",
			).Replace(model)
			id = "pending && closed => invalidated"
		}
		sys := proofSystem(t, map[string][]byte{"model.gt": []byte(model)}, "safe")
		pool, err := engine.Pool(nil, sys.Fields, true)
		if err != nil {
			t.Fatal(err)
		}
		var selected []engine.Candidate
		for _, candidate := range pool {
			if candidate.ID == id {
				selected = append(selected, candidate)
			}
		}
		if p := Certify(sys, selected, id); !p.Complete() {
			t.Fatalf("proof with %s: %+v", id, p)
		}
	}
}

func TestCertifyDirect(t *testing.T) {
	for _, name := range []string{"grants", "inventory", "source"} {
		t.Run(name, func(t *testing.T) {
			sys := proofSystem(t, map[string][]byte{"model.gt": []byte(proofFixture(t, name))}, "safe")
			if p := Certify(sys, nil, "direct"); !p.Complete() {
				t.Fatalf("direct safety proof: %+v", p)
			}
		})
	}
}

func TestCertifyFreshNames(t *testing.T) {
	const model = `package collision
type State = View{ready: Bool}
type Event = Some | None
func initial() State { View(false) }
func step(s State, e Event) State { s }
func head(s State) Bool { !s.ready }
func _invRegion(s State) Bool { false }
law _inv_Base() { true }
`
	files := map[string][]byte{"model.gt": []byte(model)}
	sys := proofSystem(t, files, "head")
	p := Certify(sys, nil, "direct")
	if !p.Complete() {
		t.Fatalf("shadowed names: %+v", p)
	}
	files[sys.ProofFile] = p.Source
	proofSystem(t, files, "head")
}

func TestCertifyImpossibleBranch(t *testing.T) {
	const model = `package unreachable
type State = {a: Bool, b: Bool}
type Event = Tick
func initial() State { State(false, false) }
func step(s State, e Event) State { if s.a && s.b { State(true, true) } else { initial() } }
func safe(s State) Bool { !s.a || !s.b }
`
	sys := proofSystem(t, map[string][]byte{"model.gt": []byte(model)}, "safe")
	if p := Certify(sys, nil, "direct"); !p.Complete() {
		t.Fatalf("unreachable branch: %+v", p)
	}
}

func TestCertifyFuelIsNotStuck(t *testing.T) {
	var source strings.Builder
	source.WriteString(`package budget
type State = {flag: Bool}
type Event = Tick
func initial() State { State(false) }
func step(s State, e Event) State { s }
func work0(s State) Bool { true }
`)
	for n := 1; n <= 13; n++ {
		fmt.Fprintf(&source, "func work%d(s State) Bool { work%d(s) && work%d(s) }\n", n, n-1, n-1)
	}
	sys := proofSystem(t, map[string][]byte{"model.gt": []byte(source.String())}, "work13")
	if p := Certify(sys, nil, "direct"); p.Base != "BOUNDED" || p.Preservation != "BOUNDED" || p.Consequence != "BOUNDED" || len(p.Source) != 0 || !strings.Contains(p.Reason, "step limit") {
		t.Fatalf("fuel exhaustion must not become UNKNOWN or proof: %+v", p)
	}
}
