package synth

import (
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
)

const relationAccess = planAccess + `func allowed(s Seen, action Action) Bool {
  match action {
    Wait => !s.ready && !s.connected && !(false && s.retry)
    Preserve => s.connected && (!s.ready || s.retry)
    Publish => s.ready && (s.logged || !s.logged)
    Withdraw => s.revoked || s.fault || s.replaced || s.retry
  }
}
func blocked(s Seen) Bool { s.fault && !s.ready }
invariant permission(x Seen) { allowed(x, decide(x)) }
invariant recovery(y Seen) requires blocked(y) && y.fault {
  (decide(y{ready: true}),
   decide(y{revoked: false, fault: false, replaced: false, ready: true}),
   decide(y{revoked: false, fault: false, replaced: false, connected: true}),
   decide(y)) == (Withdraw, Publish, Preserve, Withdraw)
}
`

func TestRelationProofFlatAndCut(t *testing.T) {
	table, err := Analyze(relationAccess)
	if err != nil {
		t.Fatal(err)
	}
	for _, auto := range []bool{false, true} {
		out, evidence, err := EmitWithPlan(table, auto)
		if err != nil || len(out) == 0 || len(evidence.Obligations) != 2 {
			t.Fatalf("auto=%t: %+v: %v", auto, evidence, err)
		}
		// Only Publish needs the proof-only logged bit. No arm needs retry.
		// The flat tree branches on connected before the pinned fault;
		// the cut blocks both the original and updated calls before then.
		permission, recovery := 12, 3
		if auto {
			if evidence.Plan == nil || evidence.Plan.Shape != "cut" {
				t.Fatalf("expected a cut, got %+v", evidence.Plan)
			}
			permission, recovery = 7, 2
		}
		p, q := evidence.Obligations[0], evidence.Obligations[1]
		if p.Status != "PROVED" || p.Premises != 128 || p.Examined != permission ||
			q.Status != "PROVED" || q.Premises != 32 || q.Examined != recovery {
			t.Fatalf("auto=%t: %+v\n%s", auto, evidence.Obligations, out)
		}
	}
}

func TestRelationProofLeastCounterexample(t *testing.T) {
	// With the cut the first Publish violation precedes a smaller row
	// depending on logged. In the tuple, the first call reads replaced
	// before the second call reads ready. Neither traversal is row order.
	for _, tc := range []struct {
		claim, proof, expected, actual string
	}{
		{`func restricted(s Seen, action Action) Bool {
  match action { Publish => false; Withdraw => !s.logged; Wait => true; Preserve => true }
}
invariant denied(x Seen) requires x.retry { restricted(x, decide(x)) } proof { refl }
`, "authored", "true", "false"},
		{`invariant retrying(x Seen) requires x.logged && x.retry {
  (decide(x{ready: false, connected: false, revoked: false, fault: false}),
   decide(x{revoked: false, connected: false, replaced: false, fault: false}),
   decide(x)) == (Wait, Wait, Wait)
}
`, "generated", "(Wait, Wait, Wait)", "(Withdraw, Wait, Withdraw)"},
	} {
		table, err := Analyze(planAccess + tc.claim)
		if err != nil {
			t.Fatal(err)
		}
		for _, auto := range []bool{false, true} {
			out, ev, err := EmitWithPlan(table, auto)
			var failure *Failure
			if out != nil || !errors.As(err, &failure) || !failure.Defined || failure.Phase != "obligations" ||
				failure.Outcome != "COUNTEREXAMPLE" || len(ev.Obligations) != 1 {
				t.Fatalf("auto=%t: expected confirmed violation: %+v: %v", auto, ev, err)
			}
			r := ev.Obligations[0]
			want := map[string]bool{"ready": false, "logged": true, "revoked": false, "connected": false,
				"fault": false, "retry": true, "replaced": true}
			if r.Status != "COUNTEREXAMPLE" || r.Proof != tc.proof || !maps.Equal(r.Input, want) ||
				r.Actual != tc.actual || r.Expected != tc.expected || r.Examined == 0 || r.Examined >= r.Premises {
				t.Fatalf("auto=%t: %+v: %v", auto, r, err)
			}
		}
	}
}

func TestRelationProofPreservesAuthoredScript(t *testing.T) {
	table, err := Analyze(relationAccess + `invariant manual(s Seen) { allowed(s, decide(s)) } proof { refl }`)
	if err != nil {
		t.Fatal(err)
	}
	out, ev, err := EmitWithPlan(table, false)
	var failure *Failure
	if out != nil || !errors.As(err, &failure) || failure.Outcome != "UNKNOWN" || !strings.Contains(err.Error(), "stuck normal forms differ") {
		t.Fatalf("incorrect authored proof silently replaced or reported as a violation: %v", err)
	}
	if len(ev.Obligations) != 3 || ev.Obligations[2].Proof != "authored" || ev.Obligations[2].Examined != 12 {
		t.Fatalf("missing diagnostics for authored proof: %+v", ev.Obligations)
	}
}

func TestRelationProofBudgets(t *testing.T) {
	table, err := Analyze(chooseBit + `invariant pair(z Bits) requires z.b {
  (choose(z), choose(z{a: false, b: false}), choose(z{a: false})) == (true, false, true)
}`)
	if err != nil {
		t.Fatal(err)
	}
	e := emitter{Table: table, remaining: maxNodes, planned: true}
	root, err := e.decision(table.Axes, table.Results)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := readDecision(table, root)
	if err != nil {
		t.Fatal(err)
	}
	law := table.File.Decls[len(table.File.Decls)-1].(*ast.LawDecl)
	var r ObligationReport
	prove := func(generate bool) (*ast.ProofDecl, error) {
		return e.relationProof(table, reader, law, table.claims[law], &r, generate)
	}
	// One free selector on the original binder, two terminal cubes.
	e.search = maxProofSearch - 3
	before := e.remaining
	proof, err := prove(true)
	if err != nil || proof == nil || e.search != maxProofSearch || r.Examined != 2 {
		t.Fatalf("exact search limit: %d visits, %+v: %v", e.search, r, err)
	}
	nodes := 1 + len(law.Params)
	ast.Walk(proof.Body, func(ast.Node) { nodes++ })
	if before-e.remaining != nodes {
		t.Fatalf("charged %d nodes, emitted %d", before-e.remaining, nodes)
	}
	if p, err := prove(true); p != nil || err == nil || !strings.Contains(err.Error(), "UNKNOWN: proof search limit") {
		t.Fatalf("exceeded shared search limit: %v", err)
	}
	e.remaining = 0
	if p, err := prove(false); p != nil || err != nil || r.Premises != 2 || r.Examined != 2 {
		t.Fatalf("authored proof required generation budget: %+v: %v", r, err)
	}
	e.search, e.remaining = 0, nodes
	if _, err := prove(true); err != nil || e.remaining != 0 {
		t.Fatalf("exact node limit: %d left, %v", e.remaining, err)
	}
	e.remaining = nodes - 1
	if p, err := prove(true); p != nil || err == nil || !strings.Contains(err.Error(), "UNKNOWN: generated node limit") {
		t.Fatalf("accepted a truncated script: %v", err)
	}
}
