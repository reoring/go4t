package population

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/verify"
	engine "github.com/reoring/go4t/verify/population"
)

func driverSystem(t *testing.T) *System {
	t.Helper()
	// Both eventTick and gate collide with Go mirror names. The selection
	// needs a named helper and an ordinal projection simultaneously.
	const model = `package gates
//go4t:population Gates
//go4t:shared Gate
//go4t:participant Worker
//go4t:transition eventTick
//go4t:global safe

type Gate = Flags{ready: Bool, closed: Bool, sent: Bool}
type Worker = Idle | Taken
type Event = Tick
func initialShared() Gate { Flags(true, false, false) }
func initialWorker() Worker { Taken }
func eventTick(g Gate, a Worker, _e Event) (Gate, Worker) {
  let taken = match a { Idle => false; Taken => true }
  if g.sent || (taken && !g.ready) { (g{closed: true}, a) } else { (g, a) }
}
func safe(g Gate) Bool { !g.closed }
func gate(g Gate) Bool { !g.sent }
func never(_g Gate, _a Worker, _b Worker) Bool { false }
`
	s, err := Load(Request{Name: "Gates", Tool: "test", Files: map[string][]byte{"gates.gt": []byte(model)}, Candidates: []string{"never", "gate"}})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPopulationDriverOrdinalSelection(t *testing.T) {
	s := driverSystem(t)
	candidates, err := pool(s, false)
	if err != nil {
		t.Fatal(err)
	}
	// A consistent permutation of pack and unpack could still pass a BFS.
	// Bind the schema independently to worker ordinal 1 and shared bit 0.
	candidates = append(candidates, engine.Helper{
		ID: "a.Taken => g.ready", Arity: 1,
		If:   []engine.Atom{{Argument: 1, Index: 1, Enum: true, Name: "Taken"}},
		Then: engine.Atom{Argument: 0, Index: 0, Name: "ready"},
	})
	d, err := execute(context.Background(), s, Operation{Pool: candidates, Pairs: 10000}, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if r := d.Selection; r.Bound != "" || r.Problem != "" || !slices.Equal(r.Kept, []int{1, 2}) {
		t.Fatalf("expected gate and the Taken projection, got %+v", r)
	}
}

func TestPopulationDriverEmptyReplay(t *testing.T) {
	src, err := os.ReadFile("../../cmd/go4t/testdata/populations/writers.gt")
	if err != nil {
		t.Fatal(err)
	}
	s, err := Load(Request{Name: "Writers", Tool: "test", Files: map[string][]byte{"writers.gt": src}})
	if err != nil {
		t.Fatal(err)
	}
	// A JSON null here would silently turn a zero-action replay into BFS.
	var path []engine.Action
	q := &engine.Search{Size: 2, Depth: 0, Replay: &path}
	d, err := execute(context.Background(), s, Operation{Search: q}, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if r := d.Search; r.Verdict != verify.Tested || r.Checked != 1 {
		t.Fatalf("expected just the initial state, got %+v", r)
	}
}

func TestPopulationDriverRejectsMismatchedMirrors(t *testing.T) {
	s := driverSystem(t)
	pkg, err := codegen.GeneratePackage(s.Program, "candidate", "", codegen.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*System)
	}{
		{"record order", func(s *System) { s.Shared.Fields = []string{"closed", "ready", "sent"} }},
		{"record constructor", func(s *System) { s.Shared.Constructor = "Gate" }},
		{"worker order", func(s *System) { s.Worker.Variants = []string{"Taken", "Idle"} }},
		{"singleton alphabet", func(s *System) { s.Events = []string{"Tock"} }},
		{"false Bool", func(s *System) { s.Worker = Domain{Name: "Worker", Kind: "bool"} }},
		{"Go wrapper as source", func(s *System) { s.Step = "EventTickFn" }},
		{"unresolved candidate", func(s *System) { s.Extra = []Predicate{{Name: "other"}} }},
	} {
		changed := *s
		tc.change(&changed)
		if _, err := populationDriver(&changed, pkg.Exports); err == nil {
			t.Errorf("accepted %s", tc.name)
		}
	}
	fields := pkg.Exports.Records["Gate"]
	fields[0], fields[1] = fields[1], fields[0]
	if _, err := populationDriver(s, pkg.Exports); err == nil {
		t.Error("accepted reordered Go mirror fields")
	}
}

func TestPopulationDriverRejectsIncompleteResults(t *testing.T) {
	bit := Domain{Name: "Bool", Kind: "bool"}
	s := &System{Model: Model{Shared: bit, Worker: bit, Global: "safe", Events: []string{"Tick"}}}
	op := Operation{Pool: []engine.Helper{{ID: "first"}, {ID: "second"}}, Pairs: 100}
	for _, kept := range [][]int{{-1}, {2}, {0, 0}, {1, 0}} {
		r := &engine.Selection{Rounds: 1, Pairs: 10, Kept: kept}
		if err := validateDiagnostic(s, op, Diagnostic{Selection: r}); err == nil {
			t.Errorf("accepted invalid indices %v", kept)
		}
	}
	for _, r := range []engine.Selection{{}, {Rounds: 2, Pairs: 7}} {
		if err := validateDiagnostic(s, op, Diagnostic{Selection: &r}); err == nil {
			t.Errorf("accepted incomplete selection as a fixed point: %+v", r)
		}
	}
	op = Operation{Search: &engine.Search{Size: 2, Depth: -1, Replay: &[]engine.Action{{Actor: 0, Event: "Tick"}}}}
	for _, r := range []engine.Result{
		{Verdict: verify.Proved, Checked: 1},
		{Verdict: verify.Exhaustive, Checked: 1},
		{Verdict: verify.Tested},
		{Verdict: verify.Counterexample, Failed: "global", Checked: 1},
		{Verdict: verify.Counterexample, Failed: "global", Checked: 2, Trace: &[]engine.Action{{Actor: 1, Event: "Tick"}}},
	} {
		if err := validateDiagnostic(s, op, Diagnostic{Search: &r}); err == nil {
			t.Errorf("accepted invalid replay report %+v", r)
		}
	}
}
