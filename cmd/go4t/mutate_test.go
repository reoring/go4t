package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/mutation"
)

const mutateTestModel = `package seats
type State = {free: Int, used: Int}
type Event = Move | Retry
func initial() State { State(1, 0) }
func step(s State, e Event) State {
  // 席を保持する。 Braces here are not a body boundary: } {
  match e {
    Move => s
    Retry => s
  }
}
func nonNegative(s State) Bool { s.free >= 0 && s.used >= 0 }
func safe(s State) Bool { s.free + s.used == 1 }
`

const mutateTestPlan = `{"properties":["safe"],"mutants":[{"name":"duplicate","from":"Retry => s","to":"Retry => s{used: s.used + 1}","expect":["safe"]}]}`

func mutateCLI(t *testing.T, src, plan string, status int, args ...string) mutationReport {
	t.Helper()
	dir := toolsModule(t)
	file := toolsWrite(t, filepath.Join(dir, "model.gt"), src)
	toolsWrite(t, filepath.Join(dir, "plan.json"), plan)
	cmd := append([]string{"mutate", "model.gt", "--plan", "plan.json", "--emit-report", "evidence"}, args...)
	out, diag, code := toolsCommand(t, dir, "", cmd...)
	var r mutationReport
	if err := json.Unmarshal([]byte(out), &r); err != nil || code != status || r.Passed != (status == 0) {
		t.Fatalf("mutate exit %d (want %d), JSON: %v\n%s\n%s", code, status, err, out, diag)
	}
	if r.PlanSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(plan))) {
		t.Fatalf("wrong plan pin: %q", r.PlanSHA256)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "evidence", "report.json")); err != nil || string(b) != out {
		t.Fatalf("published report differs from stdout: %v", err)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != src {
		t.Fatalf("mutate changed the original: %v", err)
	}
	return r
}

func TestMutateAlternatives(t *testing.T) {
	r := mutateCLI(t, mutateTestModel, `{"properties":["nonNegative","safe"],"mutants":[
		{"name":"reset","from":"Retry => s","to":"Retry => s{used: 1}","expect":["nonNegative","safe"]},
		{"name":"overbook","from":"Move => s","to":"Move => s{free: -1, used: 2}","expect":["nonNegative"]}
	]}`, 0)
	if !r.Cover.Minimum || !slices.Equal(r.Cover.Properties, []string{"nonNegative", "safe"}) ||
		!slices.Equal(r.Cells[0], []mutation.Outcome{mutation.Survived, mutation.Caught}) ||
		!slices.Equal(r.Cells[1], []mutation.Outcome{mutation.Caught, mutation.Survived}) {
		t.Fatalf("wrong property-by-mutant coverage: %+v", r)
	}
	if r.Results[0].Outcome != mutation.Caught || r.Results[1].Outcome != mutation.Caught || r.Baseline[0].Assessment.Protocol == r.Baseline[1].Assessment.Protocol {
		t.Fatalf("expected two attributed detections: %+v", r)
	}
	base, hit := r.Baseline[1], r.Results[0].Checks[1]
	if base.Assessment.Outcome != verify.Passed || base.Report.Verdict != verify.Exhaustive || base.Report.Checked != 1 ||
		base.Assessment.Subject == "" || hit.Assessment.Subject == "" || base.Assessment.Subject == hit.Assessment.Subject ||
		base.Assessment.Protocol == "" || base.Assessment.Protocol != hit.Assessment.Protocol ||
		hit.Assessment.Failure != (verify.FailureID{Domain: "safety", Property: "safe", Kind: "INVARIANT_VIOLATED"}) ||
		hit.Report.Verdict != verify.Counterexample || !slices.Equal(hit.Report.Events, []string{"Retry"}) {
		t.Fatalf("misattributed failure: %+v vs %+v", base, hit)
	}
}

func TestMutateFindings(t *testing.T) {
	r := mutateCLI(t, mutateTestModel, `{"properties":["safe","nonNegative"],"mutants":[
		{"name":"wrong","from":"Retry => s","to":"Retry => s{used: 1}","expect":["nonNegative"]},
		{"name":"survivor","from":"Retry => s","to":"Retry => s{free: 0, used: 1}","expect":["safe"]},
		{"name":"stopped","from":"Retry => s","to":"Retry => s{free: s.free - 1, used: s.used + 1}","expect":["nonNegative"]},
		{"name":"type","from":"Retry => s","to":"Retry => missing","expect":["safe"]},
		{"name":"syntax","from":"Retry => s","to":"Retry =>","expect":["safe"]},
		{"name":"oracle","from":"s.free + s.used == 1","to":"false","expect":["safe"]},
		{"name":"initial","from":"State(1, 0)","to":"State(0, 0)","expect":["safe"]},
		{"name":"ambiguous","from":"=> s","to":"=> State(0, 0)","expect":["safe"]},
		{"name":"escape","from":"Retry => s","to":"Retry => s } }\nfunc other(s State, e Event) State { match e { Move => s | Retry => s","expect":["safe"]},
		{"name":"noop","from":"Retry => s","to":"Retry => s","expect":["safe"]}
	]}`, 1, "--states", "2")
	wrong, survivor, stopped := r.Results[0], r.Results[1], r.Results[2]
	if wrong.Outcome != mutation.WrongFailure || wrong.Checks[0].Assessment.Failure.Property != "safe" ||
		survivor.Outcome != mutation.Survived || survivor.Suggestions != nil || survivor.Checks[0].Report.Checked != 2 ||
		stopped.Outcome != mutation.Inconclusive || stopped.Checks[1].Report.Verdict != verify.Bounded || stopped.Checks[1].Report.Checked != 2 ||
		r.Cover.Complete || r.Cover.Minimum || len(r.Cover.Uncovered) != len(r.Results) {
		t.Fatalf("false detection or missing diagnostic: %+v", r)
	}
	for _, invalid := range r.Results[3:] {
		if invalid.Outcome != mutation.InvalidMutant || invalid.Error == "" || invalid.Checks[0].Report != nil {
			t.Errorf("executed or misclassified invalid mutant: %+v", invalid)
		}
	}
	if !strings.Contains(r.Results[8].Error, "outside the step body") {
		t.Fatalf("injected valid declaration escaped parser boundary check: %+v", r.Results[8])
	}
}

func TestMutateBaselineFailure(t *testing.T) {
	r := mutateCLI(t, strings.Replace(mutateTestModel, "State(1, 0)", "State(0, 0)", 1), mutateTestPlan, 1)
	if b := r.Baseline[0]; b.Report.Verdict != verify.Counterexample || b.Report.Checked != 1 || len(b.Report.Events) != 0 ||
		r.Results[0].Outcome != mutation.BaselineFailed || r.Cover.Complete {
		t.Fatalf("unsafe initial state counted as a detection: %+v", r)
	}
}

func TestMutateCoverBudget(t *testing.T) {
	r := mutateCLI(t, mutateTestModel, mutateTestPlan, 0, "--states", "2", "--cover-budget", "0")
	if r.Results[0].Outcome != mutation.Caught || !r.Cover.Complete || !r.Cover.Bounded || r.Cover.Minimum {
		t.Fatalf("coverage budget must not discard or overstate an actual witness: %+v", r)
	}
}

func TestMutateValidation(t *testing.T) {
	dir := toolsModule(t)
	model := toolsWrite(t, filepath.Join(dir, "model.gt"), mutateTestModel)
	plan := toolsWrite(t, filepath.Join(dir, "plan.json"), mutateTestPlan)
	reject := func(want string, args ...string) {
		t.Helper()
		out, diag, status := toolsCommand(t, dir, "", append([]string{"mutate", "model.gt", "--plan", "plan.json"}, args...)...)
		if status == 0 || out != "" || !strings.Contains(diag, want) {
			t.Errorf("expected rejection containing %q; exit %d: %s %s", want, status, out, diag)
		}
	}
	reject("positive states", "--states", "0")
	reject("positive states", "--timeout", "0s")
	reject("nonnegative cover budget", "--cover-budget", "-1")
	reject("existing destination", "--emit-report", "plan.json")
	for _, test := range []struct{ old, replacement, want string }{
		{`"name":`, `"command":"go", "name":`, "unknown JSON field"},
		{`"name":`, `"name":"other", "name":`, "duplicate JSON key"},
		{`"properties":["safe"]`, `"properties":["safe","safe"]`, "duplicate property"},
		{`"expect":["safe"]`, `"expect":["unknown"]`, "expected property"},
		{`"expect":["safe"]`, `"expect":[]`, "nonempty expect"},
		{`"to":"Retry => s{used: s.used + 1}",`, ``, "requires from, to"},
	} {
		toolsWrite(t, plan, strings.Replace(mutateTestPlan, test.old, test.replacement, 1))
		reject(test.want)
	}
	toolsWrite(t, plan, mutateTestPlan)
	toolsWrite(t, model, strings.Replace(mutateTestModel, "package seats", "package seats\nimport \"std/io\"", 1))
	reject("cannot import")
	toolsWrite(t, model, mutateTestModel+`extern func other() Bool = "clitoolstest".Other`)
	reject("extern")
	toolsWrite(t, model, strings.Replace(mutateTestModel, "s.free + s.used == 1", "oracle(s)", 1)+`func oracle(s State) Bool { step(s, Retry).used == 0 }`)
	reject("independent of step")
}
