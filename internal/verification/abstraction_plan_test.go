package verification

import (
	"reflect"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/contract"
	a "github.com/reoring/go4t/verify/abstraction"
	"github.com/reoring/go4t/verify/temporal"
)

const abstractionModel = `package gate
type Phase = Waiting | Ready | Unused
type Flags = {armed: Bool, phase: Phase}
type State = {flags: Flags, hidden: Bool}
type Event = Patch | Idle | Blocked
type Observation = {isReady: Bool, phase: Phase}
type Effect = Inspect | Attempt | Reject | Commit
func initial() State { State(Flags(true, Waiting), false) }
func step(s State, e Event) State {
  match e { Patch => State(Flags(false, Ready), false) | Idle | Blocked => s }
}
func eventPatch(s State) Bool { s.flags.armed }
func done(s State) Bool { !s.flags.armed }
func legal(s State, e Event) Bool { match e { Blocked => false | _ => true } }
func active(s State, e Event) Bool { match e { Patch => s.flags.armed | _ => legal(s, e) } }
func credit(s State, e Event, next State) Bool { active(s, e) }
func observation(s State) Observation { Observation(done(s), s.flags.phase) }
func required(s State, e Event, next State) List[Effect] {
  if s.flags.armed && done(next) { [Inspect, Attempt, Reject, Inspect] } else { [] }
}
func calls(s State, e Event, next State) Int { if s.flags.armed { 9223372036854775807 } else { 0 } }
func loop(s State) Bool { loop(s) }
`

const abstractionDirectives = `package gate
//go4t:progress Retry
//go4t:when eventPatch
//go4t:eventually done
//go4t:enabled active
//go4t:taken credit
//go4t:weak Patch
//go4t:candidates Idle Patch
//go4t:conformance Sync
//go4t:observe observation
//go4t:allowed legal
//go4t:effects required
//go4t:reads Commit Inspect
//go4t:cost calls
//go4t:abstraction Full
//go4t:preserve-invariant eventPatch
//go4t:preserve-invariant done
//go4t:preserve-progress Retry
//go4t:preserve-conformance Sync
//go4t:predicate eventPatch
//go4t:explain Patch Attempt Reject
`

func abstractionRequest(t *testing.T, model, directives string) AbstractionRequest {
	t.Helper()
	pr := progressResolverRequest(t, t.TempDir(), model, directives)
	return AbstractionRequest{Modules: pr.Modules, Program: pr.Program,
		SourceDigest: contract.Fingerprint(model, directives), Tool: "build-17",
		Request: a.Request{Plan: a.Plan{Name: "Full"}, Limits: a.Limits{Depth: 1, States: 2, Edges: 4}},
	}
}

func TestAbstractionResolutionAndSharedGuard(t *testing.T) {
	req := abstractionRequest(t, abstractionModel, abstractionDirectives)
	want := a.Plan{Name: "Full", Invariants: []string{"eventPatch", "done"}, Progress: "Retry", Conformance: "Sync",
		Fields:  []a.Field{{Name: "isReady"}, {Name: "phase", Values: []string{"Waiting", "Ready", "Unused"}}},
		Effects: []string{"Inspect", "Attempt", "Reject", "Commit"}, Reads: []string{"Inspect", "Commit"}, Cost: true,
		Fairness: temporal.Fairness{Weak: []string{"Patch"}}, Candidates: []string{"Patch", "Idle"},
		Predicates: []string{"eventPatch"}, Explain: []a.ExplanationRequest{{Event: "Patch", Attempt: "Attempt", Reject: "Reject"}},
	}
	got, err := ResolveAbstraction(req)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("resolved plan: %+v, %v", got, err)
	}
	// Named callers cannot check a weaker schema merely by keeping the name.
	for _, change := range []func(*a.Plan){
		func(p *a.Plan) { p.Invariants = p.Invariants[:1] },
		func(p *a.Plan) { p.Fields[1].Values = p.Fields[1].Values[:2] },
		func(p *a.Plan) { p.Reads = nil },
		func(p *a.Plan) { p.Cost = false },
		func(p *a.Plan) { p.Fairness.Weak = nil },
		func(p *a.Plan) { p.Explain = nil },
		func(p *a.Plan) { p.Auto = true },
	} {
		bad, err := ResolveAbstraction(req)
		if err != nil {
			t.Fatal(err)
		}
		change(&bad)
		check := req
		check.Request.Check = &a.Artifact{Plan: bad}
		if _, err := ResolveAbstraction(check); err == nil || !strings.Contains(err.Error(), "preservation plan") {
			t.Fatalf("accepted another question: %+v, %v", bad, err)
		}
	}
	pr, err := resolveProgress(ProgressRequest{Modules: req.Modules, Program: req.Program, Name: "Retry"})
	if err != nil || pr.Allowed != "legal" {
		t.Fatalf("progress guard: %+v, %v", pr, err)
	}
	cf, err := resolveConformance(ConformanceRequest{Modules: req.Modules, Program: req.Program, Name: "Sync"})
	if err != nil || cf.Allowed != "legal" {
		t.Fatalf("conformance guard: %+v, %v", cf, err)
	}
	req.Request.Plan = a.Plan{Invariants: []string{"done"}}
	inline, err := resolveAbstraction(req)
	if err != nil || !reflect.DeepEqual(inline.Plan, req.Request.Plan) || inline.progress.Allowed != "legal" || inline.facts != nil {
		t.Fatalf("inline selection inherited unrelated declarations or lost its guard: %+v, %v", inline, err)
	}
}

func TestAbstractionInvariantOnlyGuard(t *testing.T) {
	for _, header := range []string{"", "//go4t:abstraction Full\n//go4t:preserve-invariant head\n"} {
		req := abstractionRequest(t, progressResolverModel, "package gate\n"+header+"//go4t:allowed legal\n")
		if header == "" {
			req.Request.Plan = a.Plan{Invariants: []string{"head"}}
		}
		p, err := resolveAbstraction(req)
		if err != nil || p.progress.Allowed != "legal" || p.Progress != "" || p.Conformance != "" {
			t.Fatalf("invariant-only guard: %+v, %v", p, err)
		}
	}
}

func TestAbstractionRejectsMalformedDirectives(t *testing.T) {
	for _, tc := range []struct{ old, replacement, want string }{
		{"abstraction Full", "abstraction Other", "requested abstraction"},
		{"abstraction Full", "abstraction _", "invalid"},
		{"abstraction Full", "abstraction Full\n//go4t:abstraction Full", "duplicate"},
		{"//go4t:abstraction Full", "", "before"},
		{"preserve-progress Retry", "preserve-progress Other", "requested progress"},
		{"preserve-conformance Sync", "preserve-conformance Wrong", "requested conformance"},
		{"preserve-invariant done", "preserve-invariant eventPatch", "duplicate"},
		{"preserve-invariant done", "preserve-invariant legal", "legal(State) Bool"},
		{"predicate eventPatch", "predicate EventPatchFn", "public"},
		{"predicate eventPatch", "predicate eventPatch done", "invalid"},
		{"predicate eventPatch", "predicate loop", "recursive"},
		{"predicate eventPatch", "predicate observation", "observation(State) Bool"},
		{"explain Patch Attempt Reject", "explain Patch Reject", "invalid"},
		{"explain Patch Attempt Reject", "explain Missing Attempt Reject", "unknown event"},
		{"explain Patch Attempt Reject", "explain Patch Inspect Inspect", "distinct"},
		{"explain Patch Attempt Reject", "explain Patch Attempt Missing", "unknown effect"},
		{"//go4t:preserve-conformance Sync", "", "requires preserved conformance"},
		{"reads Commit Inspect", "reads Inspect Inspect", "duplicate effect"},
		{"observe observation", "observe done", "record"},
		{"cost calls", "cost credit", "credit(State, Event, State) Int"},
		{"enabled active", "enabled credit", "credit(State, Event) Bool"},
	} {
		directives := strings.Replace(abstractionDirectives, tc.old, tc.replacement, 1)
		if _, err := ResolveAbstraction(abstractionRequest(t, abstractionModel, directives)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: expected %q, got %v", tc.replacement, tc.want, err)
		}
	}
}
