package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/observation"
	"github.com/reoring/go4t/verify/property"
	"github.com/reoring/go4t/verify/reach"
)

// Run the same inputs through the public front door, not via a different
// in-process evaluator. Exit 1 by itself is never a counterexample.
func TestGuidedExamples(t *testing.T) {
	dir := toolsModule(t)
	root, err := filepath.Abs("../../examples/guided")
	if err != nil {
		t.Fatal(err)
	}
	run := func(code int, result any, args ...string) {
		t.Helper()
		out, diag, actual := toolsCommand(t, dir, "", args...)
		if err := json.Unmarshal([]byte(out), result); err != nil || code != actual {
			t.Fatalf("%q: exit=%d, %v\n%s\n%s", args, actual, err, out, diag)
		}
	}
	model := filepath.Join(root, "publication")
	t.Run("same state different histories", func(t *testing.T) {
		var report struct {
			Traversal verify.Verdict
			Reach     reach.Report
			Domain    struct {
				Class         string
				Checked, Hits int
			}
			Sensitivity struct {
				Edits         int
				SafeSatisfied int `json:"safe_satisfied"`
			}
		}
		run(0, &report, "explore", model, "--reach", "Publication", "--analyze-vacuity", "--sensitivity", "--emit-evidence", "changes")
		if report.Traversal != verify.Exhaustive || !report.Reach.Success() || report.Domain.Class != "DOMAIN_VALID" || report.Domain.Checked != 3 || report.Domain.Hits != 3 || report.Sensitivity.Edits != 12 || report.Sensitivity.SafeSatisfied != 12 {
			t.Fatalf("domain report: %+v", report)
		}
		type history struct {
			Traversal  verify.Verdict
			Status     string
			Witness    struct{ Events []string }
			Pairs      []struct{ Left, Right []string }
			Refinement observation.Result
		}
		var bad, ok history
		run(1, &bad, "explore", model, "--history", "PriorApproval", "--emit-evidence", "monitor")
		if bad.Traversal != verify.Exhaustive || bad.Status != "VIOLATED" || !slices.Equal(bad.Witness.Events, []string{"Publish"}) || len(bad.Pairs) == 0 || !bad.Refinement.Complete || bad.Refinement.Cost != 3 || !slices.Equal(bad.Refinement.Fields, []string{"receipt"}) {
			t.Fatalf("history report: %+v", bad)
		}
		src, err := os.ReadFile(filepath.Join(model, "model.gt"))
		if err != nil {
			t.Fatal(err)
		}
		toolsWrite(t, filepath.Join(dir, "fixed.gt"), strings.Replace(string(src), "    (Waiting, Publish) => Live\n", "", 1))
		run(0, &ok, "explore", "fixed.gt", "--history", "PriorApproval")
		if ok.Traversal != verify.Exhaustive || ok.Status != "SATISFIED" || len(ok.Pairs) != 0 {
			t.Fatalf("repaired release still ambiguous: %+v", ok)
		}
		t.Logf("%d/%d type values safe, %d undetected edits; %s after %v; %d pairs require %v, fixed=%s", report.Domain.Hits, report.Domain.Checked, report.Sensitivity.SafeSatisfied, bad.Status, bad.Witness.Events, len(bad.Pairs), bad.Refinement.Fields, ok.Status)
	})
	t.Run("schedule replay", func(t *testing.T) {
		var r struct {
			Verdict verify.Verdict
			Stats   struct {
				Confirmed, Fresh, Branched int
				Hits                       map[string]int
			}
		}
		run(0, &r, "simulate", model, "--scenario", "Race", "--guide", "Approval", "--trials", "16", "--seed", "42", "--emit-evidence", "schedule")
		if r.Verdict != verify.Tested || r.Stats.Confirmed != 16 || r.Stats.Fresh+r.Stats.Branched != 16 || r.Stats.Hits["waitingForPublish"] == 0 {
			t.Fatalf("schedule: %+v", r)
		}
		var replay struct{ Verdict verify.Verdict }
		run(0, &replay, "simulate", model, "--replay", "schedule")
		if replay.Verdict != verify.Tested {
			t.Fatal(replay)
		}
		t.Logf("guided execution stats: %+v", r.Stats)
	})
	t.Run("campaign and regressions", func(t *testing.T) {
		target := filepath.Join(root, "checkout")
		args := []string{"test", target, "--campaign", "Invoice", "--guide", "Bulk", "--trials", "64", "--harvest", "all", "--shrink"}
		var r property.CampaignResult
		run(1, &r, append(slices.Clone(args), "--emit-report", "invoice")...)
		if r.Verdict != verify.Counterexample || len(r.Findings) != 2 || r.Trials != 64 || r.Mutated == 0 || len(r.Corpus) == 0 {
			t.Fatalf("campaign: %+v", r)
		}
		var names []string
		for _, f := range r.Findings {
			if f.Count < 1 || f.Reduced == nil {
				t.Fatalf("missing measured or reduced witness: %+v", f)
			}
			names = append(names, f.ID.Property)
		}
		slices.Sort(names)
		if !slices.Equal(names, []string{"correctQuantity", "correctTotal"}) {
			t.Fatal(names)
		}
		var next struct {
			Verdict                      verify.Verdict
			Regressions, Imported, Fresh int
		}
		run(1, &next, append(slices.Clone(args), "--regressions", "invoice", "--corpus", "invoice")...)
		if next.Verdict != verify.Counterexample || next.Regressions < 1 || next.Imported == 0 || next.Fresh != 64 {
			t.Fatalf("regression inputs not replayed: %+v", next)
		}
		var one property.CampaignResult
		run(1, &one, "test", target, "--property", "correctTotal", "--guide", "Bulk", "--trials", "64")
		if one.Completion != "FIRST_FAILURE" || len(one.Findings) != 1 {
			t.Fatalf("guided single predicate %+v", one)
		}
		t.Logf("%v: %d measured / %d mutated / %d confirmations; rerun %+v", names, r.Trials, r.Mutated, r.Confirmations, next)
	})
	for _, args := range [][]string{{"explore", model, "--reach", "Publication", "--history", "PriorApproval"}, {"explore", model, "--sensitivity"}, {"explore", model, "--analyze-vacuity", "--history", "PriorApproval"}, {"test", model, "--replay", "schedule", "--campaign", "Invoice"}} {
		if _, _, status := toolsCommand(t, dir, "", args...); status == 0 {
			t.Fatalf("accepted mixed modes: %q", args)
		}
	}
}
