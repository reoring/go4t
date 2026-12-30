package symbolic

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/reoring/go4t/verify"
	v "github.com/reoring/go4t/verify/symbolic"
)

func simulationModel(t *testing.T) *Model {
	t.Helper()
	const source = `package signal

type State = {shown: Bool, hidden: Bool, failed: Bool}
type Event = Reveal | Flip | Break
func initial() State { State(false, false, false) }
func healthy(s State) Bool { !s.failed }
func aliasShown(s State) Bool { s.shown }
 func next(s State, e Event) Bool {
  match e { Reveal => true | Flip => !s.shown | Break => false }
}
func step(s State, e Event) State {
  match e {
    Reveal => s{shown: s.hidden}
    Flip => s{hidden: !s.hidden}
    Break => s{failed: true}
  }
}`
	m, err := load(context.Background(), Request{Target: "healthy", Allowed: "next", Files: map[string][]byte{"model.gt": []byte(source)}})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// The hidden bit makes Reveal nondeterministic in both reached blocks.
// Flip has no allowed instance from 2; Break has none from either block.
func simulationTable() v.Graph {
	return v.Graph{Width: 2, Blocks: []uint64{0, 2}, Rows: [][][]uint64{
		{{0, 2}, {0}, nil},
		{{0, 2}, nil, nil},
	}}
}

func TestSimulationFixedTable(t *testing.T) {
	m := simulationModel(t)
	ctx := context.Background()
	check := func(predicates []string, g v.Graph) Simulation {
		return simulate(ctx, m, predicates, g, &v.Work{Limits: v.DefaultLimits()})
	}
	p, g := []string{"!healthy(s)", "s.shown"}, simulationTable()
	got := check(p, g)
	if got.Verdict != verify.Proved || got.Graph == nil {
		t.Fatalf("valid simulation: %+v", got)
	}
	// Dropping the second successor still leaves exactly the same closure.
	g.Rows[1][0] = []uint64{0}
	p[1] = "s.hidden"
	if got.Predicates[1] != "s.shown" || len(got.Graph.Rows[1][0]) != 2 {
		t.Fatal("editing discovery changed checked evidence")
	}
	for name, mutate := range map[string]func([]string, *v.Graph){
		"missing successor": func(_ []string, g *v.Graph) { g.Rows[1][0] = []uint64{0} },
		"empty enabled row": func(_ []string, g *v.Graph) { g.Rows[0][1] = nil },
		"missing event":     func(_ []string, g *v.Graph) { g.Rows[1] = g.Rows[1][:2] },
		"wrong start": func(_ []string, g *v.Graph) {
			g.Blocks[0], g.Blocks[1] = 2, 0
			g.Rows[0], g.Rows[1] = g.Rows[1], g.Rows[0]
		},
		"outside domain":   func(_ []string, g *v.Graph) { g.Rows[1][0] = []uint64{0, 2, 4} },
		"duplicate source": func(_ []string, g *v.Graph) { g.Blocks[1] = 0 },
		"unsafe block": func(_ []string, g *v.Graph) {
			g.Blocks = append(g.Blocks, 1)
			g.Rows = append(g.Rows, [][]uint64{{1}, {1}, {1}})
			g.Rows[0][1] = []uint64{0, 1}
		},
		"unreachable":     func(_ []string, g *v.Graph) { g.Rows[0][0] = []uint64{0} },
		"wrong target":    func(p []string, _ *v.Graph) { p[0] = "false" },
		"unbound field":   func(p []string, _ *v.Graph) { p[1] = "x.shown" },
		"equivalent call": func(p []string, _ *v.Graph) { p[1] = "aliasShown(s)" },
		"shadow binding":  func(p []string, _ *v.Graph) { p[1] = "{ let q = s; q.shown }" },
		"injection":       func(p []string, _ *v.Graph) { p[1] = "s.shown) } law other() { true } //" },
	} {
		t.Run(name, func(t *testing.T) {
			predicates, g := []string{"!healthy(s)", "s.shown"}, simulationTable()
			mutate(predicates, &g)
			if result := check(predicates, g); result.Verdict != verify.Unknown || result.Graph != nil || result.Predicates != nil {
				t.Fatalf("invalid simulation: %+v", result)
			}
		})
	}
}

func TestSimulationGroupedExclusion(t *testing.T) {
	m := simulationModel(t)
	active := []Predicate{{Expr: simplify(m, m.op("!", "Bool", m.Safe, nil, nil))}, {Expr: m.field(0)}}
	w := &v.Work{Limits: v.DefaultLimits()}
	ctx := context.Background()
	for _, tc := range []struct {
		event   int
		targets []uint64
		want    bool
	}{
		{0, []uint64{1, 3}, true},
		{0, []uint64{1, 2, 3}, false},   // one possible successor denies the whole cut
		{2, []uint64{0, 1, 2, 3}, true}, // the event is disabled
		{0, []uint64{4}, false},
	} {
		if ok, err := exclude(ctx, m, active, 0, tc.event, tc.targets, w); err != nil || ok != tc.want {
			t.Fatalf("event %d targets %v: %t, %v", tc.event, tc.targets, ok, err)
		}
	}
	w.Limits.Proofs = w.Proofs
	if ok, err := exclude(ctx, m, active, 0, 0, []uint64{1}, w); ok || !errors.Is(err, v.ErrLimit) {
		t.Fatalf("proof limit authorized a cut: %t, %v", ok, err)
	}
	if got := simulate(ctx, m, []string{"!healthy(s)", "s.shown"}, simulationTable(), w); got.Verdict != verify.Bounded || got.Graph != nil {
		t.Fatalf("proof limit issued evidence: %+v", got)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if ok, err := exclude(cancelled, m, active, 0, 0, []uint64{1}, w); ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled exclusion: %t, %v", ok, err)
	}
}

func TestSimulationEnumWithoutEq(t *testing.T) {
	const source = `package switcher
 type Mode = Off | On
 type State = {mode: Mode, failed: Bool}
 type Event = Toggle
 func initial() State { State(Off, false) }
 func safe(s State) Bool { !s.failed }
 func step(s State, e Event) State {
   match s.mode { Off => s{mode: On} | On => s{mode: Off} }
 }`
	ctx := context.Background()
	m, err := load(ctx, Request{Target: "safe", Files: map[string][]byte{"switcher.gt": []byte(source)}})
	if err != nil {
		t.Fatal(err)
	}
	p := []string{"!safe(s)", "(match s.mode { On => true | _ => false })"}
	g := v.Graph{Width: 2, Blocks: []uint64{0, 2}, Rows: [][][]uint64{{{2}}, {{0}}}}
	if got := simulate(ctx, m, p, g, &v.Work{Limits: v.DefaultLimits()}); got.Verdict != verify.Proved {
		t.Fatalf("enum projection: %+v", got)
	}
}

func TestSimulationWrappingReservation(t *testing.T) {
	ctx := context.Background()
	source, err := os.ReadFile("../../cmd/go4t/testdata/symbolic/reservation/model.gt")
	if err != nil {
		t.Fatal(err)
	}
	m, err := load(ctx, Request{Target: "safe", Files: map[string][]byte{"model.gt": source}})
	if err != nil {
		t.Fatal(err)
	}
	// A one-block projection: neither an unsafe state nor an unrevoked
	// pending request for the wrong next generation may be reached.
	predicates := []string{"!safe(s)", "((s.pending && (!s.revoked)) && (!((s.current + 1) == s.request)))"}
	g := v.Graph{Width: 2, Blocks: []uint64{0}, Rows: [][][]uint64{{{0}, {0}, {0}, {0}}}}
	if got := simulate(ctx, m, predicates, g, &v.Work{Limits: v.DefaultLimits()}); got.Verdict != verify.Proved {
		t.Fatalf("reservation: %+v", got)
	}
}
