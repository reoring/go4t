package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/discovery"
	"github.com/reoring/go4t/verify/mutation"
)

func TestMutateAnalyzeSeats(t *testing.T) {
	fixture := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("../../examples/counterexamples/seats", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	model := fixture("seats.gt")
	weak := mutateCLI(t, model, fixture("weak.json"), 1, "--guide-survivors", "--suggest-laws")
	r := weak.Results[0]
	d := r.Diagnosis
	// A known miss completes its matrix cell, not the detection cover.
	if r.Outcome != mutation.Survived || weak.Cells[0][0] != mutation.Survived || !weak.Cover.Complete ||
		weak.Cover.Minimum || !slices.Equal(weak.Cover.Uncovered, []string{"reset-used"}) ||
		d == nil || d.Status != mutation.MissingProperty || d.Site != "Retry" || d.Protocol == "" || d.At != 0 ||
		!slices.Equal(d.Events, []string{"Retry"}) || !slices.Equal(d.Properties, []string{"nonNegative"}) ||
		d.Boundary != "model.State" || !slices.Equal(d.ObservedFields, []string{"free", "used"}) {
		t.Fatalf("weak result: %+v diagnosis: %+v", r, d)
	}
	if len(d.Probes) != 2 || d.Probes[0].Status != mutation.NotReached || d.Probes[0].Branch != "Swap" ||
		!slices.Equal(d.Probes[0].Events, []string{"Swap"}) || d.Probes[1].Status != mutation.MissingProperty ||
		d.Probes[1].Branch != d.Site || !slices.Equal(d.Probes[1].Events, d.Events) ||
		!slices.Equal(d.Probes[1].ChangedFields, []string{"used"}) {
		t.Fatalf("missing paired control or activation: %+v", d)
	}
	if r.Suggestions == nil || r.Suggestions.Verdict != "LOST" || !slices.ContainsFunc(r.Suggestions.Candidates, func(c discovery.Candidate) bool {
		return c.Formula == "free + used == 7" && c.Witness != nil && slices.Equal(c.Witness.Events, d.Events) && c.Witness.Before == 7 && c.Witness.After == 8
	}) {
		t.Fatalf("missing checked conservation witness: %+v (%s)", r.Suggestions, r.SuggestionError)
	}
	strong := mutateCLI(t, model, fixture("strong.json"), 0, "--analyze-survivors", "--guide-survivors", "--suggest-laws")
	hit := strong.Results[0]
	s := hit.Diagnosis
	if hit.Outcome != mutation.Caught || hit.Suggestions != nil || hit.SuggestionError != "" || !strong.Cover.Complete ||
		!strong.Cover.Minimum || len(strong.Cover.Uncovered) != 0 || !slices.Equal(strong.Cover.Properties, []string{"conserve"}) ||
		hit.Checks[1].Assessment.Failure != mutationFailure("conserve") || s == nil || s.Status != mutation.Detected ||
		s.Protocol == "" || s.Protocol == d.Protocol || !slices.Equal(s.Properties, []string{"conserve"}) ||
		!slices.Equal(s.Events, hit.Checks[1].Report.Events) || !slices.Equal(s.Events, d.Events) {
		t.Fatalf("reviewed conservation result: %+v diagnosis: %+v", hit, s)
	}
	if len(s.Probes) != 1 || s.Probes[0].Status != mutation.Detected || s.Checked != 0 ||
		!slices.Equal(s.Probes[0].Events, hit.Checks[1].Report.Events) {
		t.Fatalf("expected only the original counterexample: %+v", s)
	}
}

func TestMutateGuideDelayedRead(t *testing.T) {
	model := strings.Replace(mutateTestModel, "Move => s", "Move => State(s.used, s.free)", 1) +
		`func freeOnly(s State) Bool { s.free >= 0 }`
	r := mutateCLI(t, model, `{"properties":["freeOnly"],"mutants":[
		{"name":"hidden then exposed","from":"Retry => s","to":"Retry => s{used: 1}","expect":["freeOnly"]},
		{"name":"bounded product","from":"Retry => s","to":"Retry => s{used: 1 - s.used}","expect":["freeOnly"]}
	]}`, 1, "--states", "4", "--guide-survivors")
	if !slices.Equal(r.Cells[0], []mutation.Outcome{mutation.Survived, mutation.Survived}) || r.Cover.Minimum {
		t.Fatalf("diagnosis changed the gate: %+v", r)
	}
	first, second := r.Results[0], r.Results[1]
	d := first.Diagnosis
	if first.Suggestions != nil || first.SuggestionError != "" || d == nil || d.Status != mutation.MissingProperty ||
		d.At != 0 || !slices.Equal(d.Events, []string{"Retry", "Move"}) || !slices.Equal(d.ObservedFields, []string{"free"}) ||
		len(d.Probes) != 3 || d.Probes[1].Status != mutation.NotObserved || !slices.Equal(d.Probes[1].Events, []string{"Retry"}) ||
		!slices.Equal(d.Probes[1].ChangedFields, []string{"used"}) || !slices.Equal(d.Probes[2].ChangedFields, []string{"free"}) ||
		d.Probes[2].Branch != "Retry" || !slices.Equal(d.Probes[2].Events, d.Events) {
		t.Fatalf("missing concrete feedback: %+v diagnosis: %+v", first, d)
	}
	// Each build separately fits. The distinguishing pair would be the
	// fifth product state, so neither equivalence nor a missing check follows.
	b := second.Diagnosis
	if b == nil || b.Status != mutation.Unknown || b.Reason != "state limit" || b.Checked != 4 ||
		b.Protocol == "" || b.Protocol == d.Protocol || len(b.Events) != 0 || len(b.Probes) != 0 {
		t.Fatalf("overstated bounded product: %+v diagnosis: %+v", second, b)
	}
}

func TestMutateAnalyzeSurvivors(t *testing.T) {
	model := mutateTestModel + `func freeOnly(s State) Bool { s.free >= 0 }`
	r := mutateCLI(t, model, `{"properties":["freeOnly"],"mutants":[
		{"name":"hidden","from":"Retry => s","to":"Retry => s{used: 1}","expect":["freeOnly"]},
		{"name":"same","from":"Retry => s","to":"Retry => s{used: s.used}","expect":["freeOnly"]},
		{"name":"two arms","from":"Move => s\n    Retry => s","to":"Move => s{used: 1}\n    Retry => s{used: 2}","expect":["freeOnly"]},
		{"name":"bounded","from":"Retry => s","to":"Retry => s{used: s.used + 1}","expect":["freeOnly"]},
		{"name":"ambiguous","from":"=> s","to":"=> s{used: 1}","expect":["freeOnly"]}
	]}`, 1, "--states", "3", "--analyze-survivors", "--suggest-laws")
	for i, tc := range []struct {
		outcome mutation.Outcome
		status  mutation.Diagnosis
	}{
		{mutation.Survived, mutation.NotObserved},
		{mutation.Survived, mutation.NotInfected},
		{mutation.Survived, mutation.Unknown},
		{mutation.Inconclusive, mutation.Unknown},
		{mutation.InvalidMutant, mutation.Unknown},
	} {
		got := r.Results[i]
		d := got.Diagnosis
		if got.Outcome != tc.outcome || r.Cells[0][i] != tc.outcome || d == nil || d.Status != tc.status || got.Suggestions != nil || got.SuggestionError != "" {
			t.Fatalf("%s: result %+v diagnosis %+v", got.Name, got, d)
		}
		if tc.status == mutation.Unknown {
			if d.Reason == "" || len(d.Events) != 0 {
				t.Fatalf("invented or unexplained evidence: %+v", d)
			}
		} else if !slices.Equal(d.Events, []string{"Retry"}) || !slices.Equal(d.ObservedFields, []string{"free"}) {
			t.Fatalf("wrong read projection: %+v", d)
		}
	}
}

func TestMutateAnalyzeDelayedInfection(t *testing.T) {
	model := strings.Replace(mutateTestModel, "Move => s", "Move => s{free: 0}", 1)
	r := mutateCLI(t, model, `{"properties":["nonNegative"],"mutants":[
		{"name":"after move","from":"Retry => s","to":"Retry => s{used: 1 - s.free}","expect":["nonNegative"]}
	]}`, 1, "--analyze-survivors")
	d := r.Results[0].Diagnosis
	if d == nil || d.Status != mutation.MissingProperty || d.At != 1 || !slices.Equal(d.Events, []string{"Move", "Retry"}) {
		t.Fatalf("did not execute the common prefix before probing: %+v", d)
	}
}

func TestMutateAnalyzeUnknownReads(t *testing.T) {
	model := mutateTestModel + `func partial(s State) Bool { s.free >= 0 || s.used >= 0 }`
	r := mutateCLI(t, model, `{"properties":["partial"],"mutants":[
		{"name":"short circuit","from":"Retry => s","to":"Retry => s{used: 1}","expect":["partial"]}
	]}`, 1, "--guide-survivors", "--suggest-laws")
	got := r.Results[0]
	if got.Outcome != mutation.Survived || got.Diagnosis == nil || got.Diagnosis.Status != mutation.Unknown || got.Diagnosis.Reason == "" || got.Suggestions != nil || got.SuggestionError != "" {
		t.Fatalf("possible read treated as an executed one: %+v, %+v", got, got.Diagnosis)
	}
}
