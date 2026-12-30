package main

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/reach"
)

// Keep the examples runnable together. Standalone command tests don't catch
// a plan rejecting another plan's directives, or a replay crossing modes.
func TestAdequacyExamples(t *testing.T) {
	dir := toolsModule(t)
	examples, err := filepath.Abs("../../examples")
	if err != nil {
		t.Fatal(err)
	}
	runJSON := func(want int, result any, args ...string) {
		t.Helper()
		out, diag, status := toolsCommand(t, dir, "", args...)
		if err := json.Unmarshal([]byte(out), result); err != nil || status != want {
			t.Fatalf("%q: exit %d, %v\n%s\n%s", args, status, err, out, diag)
		}
	}
	model := filepath.Join(examples, "adequacy", "publication")
	var report reach.Report
	runJSON(0, &report, "explore", model, "--reach", "Publication", "--emit-evidence", "coverage")
	if report.Traversal != verify.Exhaustive || report.Sites["always published approved"].Status != reach.Satisfied || report.Sites["reachable published"].Status != reach.Reached {
		t.Fatalf("publication: %+v", report)
	}
	progressCLI(t, dir, verify.Exhaustive, 0, model, "--progress", "Delivery", "--fairness", "declared")
	var generated, again struct {
		Verdict verify.Verdict `json:"verdict"`
	}
	runJSON(0, &generated, "simulate", model, "--scenario", "Race", "--seed", "42", "--emit-evidence", "recording")
	runJSON(0, &again, "simulate", model, "--replay", "recording")
	if generated.Verdict != verify.Tested || again.Verdict != verify.Tested {
		t.Fatalf("simulation: %v %v", generated, again)
	}
	postage := filepath.Join(examples, "adequacy", "postage")
	var failed, reproduced struct {
		Verdict verify.Verdict   `json:"verdict"`
		Failure verify.FailureID `json:"failure"`
		Minimal bool             `json:"minimal"`
	}
	runJSON(1, &failed, "test", postage, "--property", "memberRate", "--shrink", "--emit-witness", "charge")
	runJSON(1, &reproduced, "test", postage, "--replay", "charge")
	if failed.Verdict != verify.Counterexample || !failed.Minimal || !failed.Failure.Valid() || failed.Failure != reproduced.Failure || reproduced.Verdict != verify.Counterexample {
		t.Fatalf("postage %+v %+v", failed, reproduced)
	}
	for _, args := range [][]string{{"simulate", model, "--replay", "charge"}, {"test", postage, "--replay", "recording"}, {"explore", model, "--progress", "Delivery", "--reach", "Publication"}} {
		if _, _, code := toolsCommand(t, dir, "", args...); code == 0 {
			t.Fatalf("accepted incompatible modes %q", args)
		}
	}
	reservation := filepath.Join(examples, "counterexamples", "reservation")
	linear := []string{"linearize", reservation, "--history", filepath.Join(reservation, "double-charge.json")}
	var conflict, checked struct {
		Outcome string `json:"outcome"`
		Checked bool   `json:"core_checked"`
		Core    struct {
			Required []uint64 `json:"required"`
			Minimal  bool     `json:"minimal"`
		} `json:"core"`
	}
	runJSON(1, &conflict, append(linear, "--shrink", "core", "--emit-evidence", "core")...)
	runJSON(0, &checked, append(linear, "--check-core", "core")...)
	if !conflict.Core.Minimal || !slices.Equal(conflict.Core.Required, []uint64{4}) || !checked.Checked || checked.Outcome != "NON_LINEARIZABLE" {
		t.Fatalf("unexpected balance core %+v %+v", conflict, checked)
	}
	seats := filepath.Join(examples, "counterexamples", "seats")
	var trial struct {
		Results []struct {
			Outcome   string
			Diagnosis struct {
				Status string
				Events []string
			}
			Suggestions struct{ Verdict string }
		}
	}
	runJSON(1, &trial, "mutate", filepath.Join(seats, "seats.gt"), "--plan", filepath.Join(seats, "weak.json"), "--analyze-survivors", "--suggest-laws")
	if len(trial.Results) != 1 || trial.Results[0].Outcome != "SURVIVED" || trial.Results[0].Diagnosis.Status != "MISSING_PROPERTY" || !slices.Equal(trial.Results[0].Diagnosis.Events, []string{"Retry"}) || trial.Results[0].Suggestions.Verdict != "LOST" {
		t.Fatalf("unexpected diagnosis for reviewed mutation: %+v", trial)
	}
	t.Logf("published states=%d, simulation=%s, reproduced %s, necessary balance IDs=%v", report.States, again.Verdict, failed.Failure.Property, conflict.Core.Required)
}
