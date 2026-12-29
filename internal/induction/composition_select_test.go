package induction

import (
	"context"
	"os"
	"slices"
	"testing"

	engine "github.com/reoring/go4t/verify/induction"
)

func TestCompositionProjectedDelivery(t *testing.T) {
	var plan compositionPlan
	var kept []string
	for _, suffix := range []string{"A", "B", "C"} {
		fields := []string{"closed" + suffix, "pending" + suffix, "invalidated" + suffix, "visible" + suffix}
		plan.Components = append(plan.Components, component{Owns: fields})
		kept = append(kept, fields[0]+" && "+fields[1]+" => "+fields[2])
	}
	p, err := projectComposition(plan, Request{Automatic: true})
	if err != nil || len(p.pool) != 72 {
		t.Fatalf("three local pools: got %d candidates, %v", len(p.pool), err)
	}
	selected := p.retained(engine.Selection{Kept: kept, Rounds: 4, Pairs: 285111})
	if len(selected) != len(kept) {
		t.Fatalf("incomplete selection: %+v", selected)
	}
	for i, h := range selected {
		if h.Owner != i || h.Candidate.ID != kept[i] {
			t.Errorf("wrong receiver for %q: %+v", kept[i], h)
		}
	}
	for _, s := range []engine.Selection{
		{Bound: "pair limit"}, {Problem: "replay failed"}, {Initial: engine.State{"closedA": true}}, {Witness: &engine.StepWitness{Event: "ArriveA"}},
	} {
		s.Kept = kept
		if got := p.retained(s); len(got) != 0 {
			t.Errorf("incomplete selection supplied helpers: %+v", got)
		}
	}
}

func TestCompositionSharedReads(t *testing.T) {
	plan := compositionPlan{Components: []component{
		{Owns: []string{"z", "x"}, Reads: []string{"y"}},
		{Owns: []string{"y"}, Reads: []string{"x", "z"}},
		{Owns: []string{"other", "local"}},
	}}
	req := Request{Candidates: []string{"zHint", "aHint"}, Automatic: true}
	p, err := projectComposition(plan, req)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range p.pool {
		ids = append(ids, c.ID)
	}
	want := []string{
		"zHint", "aHint", "z => x", "z => y", "x => z", "x => y", "y => z", "y => x",
		"z && x => y", "z && y => x", "x && y => z", "other => local", "local => other",
	}
	if !slices.Equal(ids, want) {
		t.Fatalf("misordered, repeated or undeclared relations: %v", ids)
	}
	s := engine.Selection{Kept: []string{"aHint", "y => z", "z && x => y", "local => other"}, Rounds: 1, Pairs: 96}
	got := p.retained(s)
	if len(got) != 4 || got[0].Owner != -1 || got[0].Candidate.Function != "aHint" || got[1].Owner != -1 ||
		got[2].Owner != -1 || got[2].Candidate.Expression("s") != "(!s.z || !s.x || s.y)" || got[3].Owner != 2 {
		t.Fatalf("lost a provider or changed an expression: %+v", got)
	}
}

func TestCompositionAggregateLimit(t *testing.T) {
	data, err := os.ReadFile("../../cmd/go4t/testdata/composition/delivery.gt")
	if err != nil {
		t.Fatal(err)
	}
	req := Request{Files: map[string][]byte{"delivery.gt": data}, Automatic: true,
		Candidates: []string{"safeA", "safeB", "safeC", "fencedA", "fencedB", "fencedC", "region"}}
	sys := proofSystem(t, req.Files, "safe", req.Candidates...)
	// Eight fields contribute 224, the next five add 50 minus 24 duplicates.
	plan := compositionPlan{Components: []component{
		{Owns: sys.Fields[:8]}, {Owns: sys.Fields[8:9], Reads: sys.Fields[:4]},
		{Owns: sys.Fields[9:10]}, {Owns: sys.Fields[10:11]}, {Owns: sys.Fields[11:]},
	}}
	exact := req
	exact.Candidates = req.Candidates[:6]
	p, err := projectComposition(plan, exact)
	if err != nil || len(p.pool) != engine.MaxCandidates {
		t.Fatalf("exact limit after deduplication: %d, %v", len(p.pool), err)
	}
	pool, s, helpers, err := selectComposition(context.Background(), sys, plan, req)
	if err != nil || s.Bound == "" || pool != nil || helpers != nil || s.Pairs != 0 {
		t.Fatalf("oversized pool was truncated or executed: %+v, %v", s, err)
	}
}

func TestCompositionSelectionFixedPredicates(t *testing.T) {
	const model = eligibilityModel + `func composeTarget(s State) Bool { true }
func _composeState(s State) Bool { false }
func head(s State) Bool { s.ready }
func other(s State) Bool { true }
`
	req := Request{Files: map[string][]byte{"gate.gt": []byte(model)}, Candidates: []string{"composeTarget"}}
	sys := proofSystem(t, req.Files, "safe", req.Candidates...)
	plan := compositionPlan{Components: []component{{Guarantees: []string{"head"}}, {Guarantees: []string{"safe", "other"}}}}
	view, err := compositionSelectionView(sys, plan, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(req.Files) != 1 || sys.Target != "safe" || sys.Program.Funcs[view.Target] != nil ||
		!slices.Equal(sys.Events, view.Events) || !slices.Equal(sys.Fields, view.Fields) {
		t.Fatal("diagnostic predicate escaped its view or changed the transition domain")
	}
	// Match the resolved calls, including a shadowed prelude name, independently
	// of the renderer. The explicit candidate is optional, unlike the guarantees.
	decl := view.Program.Funcs[view.Target].Decl
	want := newCertificate(sys, []engine.Candidate{{Function: "head"}, {Function: "other"}})
	want.state = decl.Params[0].Name
	v := certificateView{certificate: want, p: view.Program, owner: view.Modules[len(view.Modules)-1].Path}
	if !v.conjunction(decl.Body.Result) {
		t.Fatal("selection did not fix the requested target and each guarantee exactly once")
	}
}
