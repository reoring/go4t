package verification

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/verify"
	c "github.com/reoring/go4t/verify/conformance"
)

const conformanceModel = `package gate
import "policy"
type State = Pending | Done
type Event = Some | Disabled
type Observation = {upToDate: Bool, phase: policy.Phase}
type Effect = Get | Patch
func initial() State { Pending }
func step(s State, e Event) State { Done }
func legal(s State, e Event) Bool { match e { Some => true | Disabled => false } }
func head(s State) Bool { true }
func goal(s State) Bool { match s { Pending => false | Done => true } }
func observation(s State) Observation {
  match s {
    Pending => Observation(false, policy.Waiting)
    Done => Observation(true, policy.Ready)
  }
}
func required(s State, e Event, next State) List[Effect] {
  match s { Pending => [Get, Patch, Get] | Done => [] }
}
func calls(s State, e Event, next State) Int { match s { Pending => 3 | Done => 0 } }
`

const conformanceDirectives = `//go4t:conformance Sync
//go4t:observe observation
//go4t:allowed legal
//go4t:effects required
//go4t:reads Get
//go4t:cost calls
`

func TestConformanceCompiledBoundary(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "policy"), 0755); err != nil {
		t.Fatal(err)
	}
	const policy = `package policy
//go4t:conformance Other
type Phase = Waiting | Ready
`
	if err := os.WriteFile(filepath.Join(dir, "policy", "policy.gt"), []byte(policy), 0644); err != nil {
		t.Fatal(err)
	}
	const directives = progressResolverPlan + conformanceDirectives
	request := func(model string) ConformanceRequest {
		t.Helper()
		p := progressResolverRequest(t, dir, model, directives)
		if plan, err := resolveProgress(p); err != nil || plan.Allowed != "legal" {
			t.Fatalf("progress lost the shared edge guard: %+v, %v", plan, err)
		}
		return ConformanceRequest{
			Modules: p.Modules, Program: p.Program, Name: "Sync", Tool: "build-17",
			SourceDigest: contract.Fingerprint(model, directives, policy),
			Limits:       c.Limits{States: 2, Edges: 2, Depth: 1, Steps: 2},
		}
	}
	req := request(conformanceModel)
	req.Contract = &contract.Input{
		Digest: contract.Fingerprint("contract"),
		Spec: contract.Spec{Version: contract.Version, Target: req.Name, Assumptions: []contract.Assumption{
			{ID: "delivery", Event: "Some", Statement: "The event is delivered."},
		}},
	}
	r, suite, err := Conformance(context.Background(), req)
	if err != nil || r.Verdict != verify.Exhaustive || suite == nil || r.Counts == nil {
		t.Fatalf("generation: %+v, %v", r, err)
	}
	if r.Contract == nil || r.Contract.Gate != contract.Blocked || r.Identity.Contract != req.Contract.Digest || r.Identity.Subject != r.Contract.SubjectSHA256 ||
		r.Identity.Name != req.Name || r.Identity.Tool != req.Tool || r.Identity != suite.Identity || suite.Validate(r.Digest) != nil {
		t.Fatalf("missing attribution or unearned contract approval: %+v", r)
	}
	if *r.Counts != (c.Counts{States: 2, Transitions: 2, SelfLoops: 1, Traces: 1, Steps: 2}) || !slices.Equal(suite.Paths[0], []string{"Some", "Some"}) {
		t.Fatalf("wrong guarded coverage: %+v, %v", r.Counts, suite.Paths)
	}
	if !maps.Equal(suite.Rows[0].State, c.Fields{"upToDate": "false", "phase": "Waiting"}) ||
		!maps.Equal(suite.Rows[1].State, c.Fields{"upToDate": "true", "phase": "Ready"}) {
		t.Fatalf("lost source field or imported constructor names: %+v", suite.Rows)
	}
	first, again := suite.Rows[0].Edges[0], suite.Rows[1].Edges[0]
	read := c.Mark{Kind: c.Read, Name: "Get"}
	if !slices.Equal(first.Marks, []c.Mark{read, {Kind: c.Effect, Name: "Patch"}, read}) || first.Cost == nil || *first.Cost != 3 ||
		len(again.Marks) != 0 || again.Cost == nil || *again.Cost != 0 {
		t.Fatalf("wrong checkpoint order or absent zero budget: %+v, %+v", first, again)
	}

	// A late invalid cost must not leave a usable prefix or wrap into uint64.
	bad := request(strings.Replace(conformanceModel, "Done => 0", "Done => 0 - 1", 1))
	r, suite, err = Conformance(context.Background(), bad)
	if err != nil || r.Verdict != verify.Unsupported || !strings.Contains(r.Reason, "negative") || suite != nil || r.Counts != nil || r.Digest != "" {
		t.Fatalf("negative cost: %+v, %v", r, err)
	}
}

// Even a well-formed, digest-consistent cover must match the requested
// signature, complete input alphabet, observation domain and search budget.
func TestConformanceRejectsDifferentQuestion(t *testing.T) {
	id := c.Identity{Name: "Sync", Tool: "build-17", Subject: contract.Fingerprint("model")}
	model := c.Model[bool]{
		Events:  []string{"Set"},
		Step:    func(bool, int) bool { return true },
		Observe: func(bool) c.Fields { return c.Fields{"phase": "Ready"} },
	}
	limits := c.Limits{Depth: 1}
	g := c.Generate(context.Background(), model, id, limits)
	plan := conformancePlan{Events: model.Events, fields: []observationField{{"phase", []string{"Ready"}}}}
	if err := validateConformanceResult(plan, id, limits, g); err != nil {
		t.Fatal(err)
	}
	for _, bounded := range []c.Limits{{Depth: 0}, {Depth: 1, States: 1}, {Depth: 1, Edges: 1}, {Depth: 1, Steps: 1}} {
		if err := validateConformanceResult(plan, id, bounded, g); err == nil {
			t.Errorf("accepted completed suite beyond %+v", bounded)
		}
	}
	for _, change := range []func(*conformancePlan){
		func(p *conformancePlan) { p.Cost = "calls" },
		func(p *conformancePlan) { p.Events = []string{"Reset"} },
		func(p *conformancePlan) { p.fields = []observationField{{"phase", []string{"Waiting"}}} },
	} {
		bad := plan
		change(&bad)
		if err := validateConformanceResult(bad, id, limits, g); err == nil {
			t.Errorf("accepted evidence for another plan: %+v", bad)
		}
	}
	id.Subject = contract.Fingerprint("another model")
	if err := validateConformanceResult(plan, id, limits, g); err == nil {
		t.Error("accepted another model's suite")
	}
}

func TestConformanceRejectsIneligiblePlans(t *testing.T) {
	const model = progressResolverModel + `type Observation = {ready: Bool}
type Effect = Get | Patch
func observation(s Snapshot) Observation { Observation(true) }
func required(s State, e Signal, next State) List[Effect] { [Get] }
func calls(s State, e Event, next Snapshot) Int { 1 }
func payloads(s State, e Event, next State) List[Observation] { [observation(s)] }
func loop(s State) Observation { loop(s) }
func _private(s State) Observation { observation(s) }
`
	const plan = "package gate\n" + conformanceDirectives
	dir := t.TempDir()
	for _, tc := range []struct{ old, replacement, want string }{
		{"gate\n//go4t:", "gate //go4t:", "standalone"},
		{"conformance Sync", "conformance Other", "Sync"},
		{"conformance Sync", "conformance Sync\n//go4t:conformance Sync", "duplicate"},
		{"//go4t:observe observation", "", "missing //go4t:observe"},
		{"observe observation", "observe observation extra", "invalid"},
		{"observe observation", "observe observation\n//go4t:observe observation", "duplicate"},
		{"observe observation", "observe _private", "public"},
		{"observe observation", "observe loop", "recursive"},
		{"observe observation", "observe head", "record"},
		{"observe observation", "observe legal", "legal(State) Observation"},
		{"allowed legal", "allowed head", "head(State, Event) Bool"},
		{"effects required", "effects payloads", "nullary"},
		{"//go4t:effects required", "", "requires //go4t:effects"},
		{"reads Get", "reads Get Get", "duplicate"},
		{"reads Get", "reads EffectGet", "unknown"},
		{"cost calls", "cost credit", "credit(State, Event, State) Int"},
		{"cost calls", "cost calls\n//go4t:read Get", "unknown"},
	} {
		p := progressResolverRequest(t, dir, model, strings.Replace(plan, tc.old, tc.replacement, 1))
		_, err := resolveConformance(ConformanceRequest{Modules: p.Modules, Program: p.Program, Name: "Sync"})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: expected %q, got %v", tc.replacement, tc.want, err)
		}
	}
}
