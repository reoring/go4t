package main

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/verify"
)

const campaignOrders = `package orders
//go4t:campaign Invoice requires eligible
//go4t:check within
//go4t:check capacity
//go4t:property within requires eligible
//go4t:guide Bulk
//go4t:target large
//go4t:maximize size
//go4t:minimize size
func eligible(n Int, member Bool) Bool { n > 0 && member }
func within(n Int, member Bool) Bool { n < 10 || !member }
func capacity(n Int, member Bool) Bool { n < 20 || !member }
func large(n Int, member Bool) Bool { n >= 20 && member }
func size(n Int, member Bool) Int { n }
`

func campaignCommand(t *testing.T, dir string, verdict verify.Verdict, args ...string) campaignEvidence {
	t.Helper()
	out, diag, status := toolsCommand(t, dir, "", append([]string{"test", "model.gt"}, args...)...)
	var r campaignEvidence
	if err := contract.DecodeStrict([]byte(out), &r); err != nil || r.Verdict != verdict || (status == 0) != (verdict == verify.Tested) {
		t.Fatalf("test %q: exit %d stdout=%s stderr=%s err=%v", args, status, out, diag, err)
	}
	return r
}

func TestCampaignHarvestAndReuse(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), campaignOrders)
	args := []string{"--campaign", "Invoice", "--guide", "Bulk"}
	r := campaignCommand(t, dir, verify.Counterexample, append(args, "--trials", "2", "--seed", "-17", "--shrink", "--emit-report", "saved")...)
	if r.Completion != "COMPLETE" || r.Trials != 2 || r.Fresh != 2 || r.Accepted != 1 || r.Rejected != 1 || r.Precondition != "eligible" ||
		len(r.Findings) != 2 || r.Probes == 0 || r.Confirmations == 0 || len(r.Corpus) != 1 || !contract.ValidSHA256(r.Digest) {
		t.Fatalf("expected two independently reduced IDs from one eligible order: %+v", r)
	}
	for i, f := range r.Findings {
		if f.ID.Property != []string{"within", "capacity"}[i] || f.Count != 1 || f.FirstSeen != 2 || f.Reduced == nil ||
			len(f.Original.Choices) != 2 || len(f.Reduced.Choices) != 2 || f.Original.Choices[0].Value != math.MaxInt64 ||
			f.Reduced.Choices[0].Value != uint64(10*(i+1)) || f.Reduced.Choices[1].Value != 0 {
			t.Fatalf("identity or representative drift: %+v", f)
		}
	}
	if feedback := r.Corpus[0].Feedback; !slices.Equal(feedback.Sites, []string{"large"}) || feedback.Max["size"] != math.MaxInt64 || feedback.Min["size"] != math.MaxInt64 {
		t.Fatalf("unexpected feedback: %+v", feedback)
	}
	// Search policy may change. Regressions run first, including the order
	// of size 10 that now fails only the first check. The retained maximum
	// is remeasured before generating another (ineligible) boundary order.
	reused := campaignCommand(t, dir, verify.Counterexample, append(args, "--regressions", "saved", "--corpus", "saved", "--trials", "1")...)
	if reused.Subject != r.Subject || reused.Protocol != r.Protocol || reused.Regressions != 2 || reused.Imported != 1 || reused.Fresh != 1 ||
		reused.Trials != 4 || reused.Accepted != 3 || reused.Rejected != 1 || len(reused.Findings) != 2 || reused.Findings[0].Count != 3 ||
		reused.Findings[1].Count != 2 || reused.Findings[1].FirstSeen != 2 || reused.Findings[0].Original.Choices[0].Value != 10 || len(reused.Corpus) != 1 {
		t.Fatalf("incorrect replay order, leakage into corpus, or missing fresh draws: %+v", reused)
	}
	guided := campaignCommand(t, dir, verify.Counterexample, append(args, "--corpus", "saved", "--trials", "2")...)
	if guided.Regressions != 0 || guided.Imported != 1 || guided.Fresh != 2 || guided.Mutated != 1 || guided.Findings[0].FirstSeen != 1 {
		t.Fatalf("corpus was not remeasured and used for mutation: %+v", guided)
	}
	single := campaignCommand(t, dir, verify.Counterexample, "--property", "within", "--guide", "Bulk", "--trials", "3")
	if single.Completion != "FIRST_FAILURE" || single.Fresh != 2 || single.Rejected != 1 || len(single.Findings) != 1 || single.Findings[0].ID.Property != "within" {
		t.Fatalf("guided property lost its own predicate or precondition: %+v", single)
	}
}

func TestCampaignCoverageAndCutoffs(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), `package flags
//go4t:campaign Both
//go4t:check first
//go4t:check second
//go4t:property disabled
//go4t:property valid
//go4t:campaign Empty requires reject
//go4t:check unsafe
func first() Bool { false }
func second() Bool { false }
func disabled(enabled Bool) Bool { !enabled }
func valid(enabled Bool) Bool { enabled || !enabled }
func reject(n Int) Bool { n != n }
func unsafe(n Int) Bool { 1 / n == 0 }
`)
	first := campaignCommand(t, dir, verify.Counterexample, "--campaign", "Both", "--harvest", "first", "--emit-report", "both")
	if first.Completion != "FIRST_FAILURE" || first.Fresh != 1 || len(first.Findings) != 2 || len(first.Corpus) != 0 {
		t.Fatalf("first failure truncated simultaneous IDs or ran extra trials: %+v", first)
	}
	again := campaignCommand(t, dir, verify.Counterexample, "--campaign", "Both", "--regressions", "both", "--trials", "1")
	if again.Regressions != 1 || again.Fresh != 1 || again.Trials != 2 || len(again.Findings) != 2 || again.Findings[1].Count != 2 {
		t.Fatalf("one empty tape witnessing both checks must run once per phase: %+v", again)
	}
	cut := campaignCommand(t, dir, verify.Counterexample, "--campaign", "Both", "--max-findings", "1", "--regressions", "both")
	if cut.Completion != "MAX_FINDINGS" || cut.Fresh != 0 || cut.Regressions != 1 || len(cut.Findings) != 1 {
		t.Fatalf("failed to retain confirmed finding at cutoff: %+v", cut)
	}
	guided := campaignCommand(t, dir, verify.Counterexample, "--property", "disabled", "--guide", "coverage", "--harvest", "all", "--trials", "2")
	if guided.Accepted != 2 || len(guided.Corpus) != 2 || guided.Mutated != 1 || guided.Findings[0].Count != 1 ||
		!slices.Equal(guided.Corpus[0].Feedback.Sites, []string{"disabled:false"}) || !slices.Equal(guided.Corpus[1].Feedback.Sites, []string{"disabled:true"}) {
		t.Fatalf("automatic coverage must measure both outcomes: %+v", guided)
	}
	campaignCommand(t, dir, verify.Tested, "--property", "valid", "--guide", "coverage", "--trials", "2")
	none := campaignCommand(t, dir, verify.Unknown, "--campaign", "Empty", "--trials", "3")
	if none.Completion != "NO_ACCEPTED" || none.Rejected != 3 || none.Accepted != 0 || len(none.Findings) != 0 {
		t.Fatalf("precondition failures counted as successful checks: %+v", none)
	}
	timeout := campaignCommand(t, dir, verify.Bounded, "--campaign", "Both", "--timeout", "1ns", "--emit-report", "unused")
	if _, err := os.Stat(filepath.Join(dir, "unused")); !os.IsNotExist(err) || timeout.Completion != "CANCELED" {
		t.Fatalf("hard timeout produced reusable evidence: %+v (%v)", timeout, err)
	}
}

func TestCampaignStrictEvidence(t *testing.T) {
	dir := toolsModule(t)
	model := toolsWrite(t, filepath.Join(dir, "model.gt"), campaignOrders)
	args := []string{"--campaign", "Invoice", "--guide", "Bulk", "--harvest", "first"}
	campaignCommand(t, dir, verify.Counterexample, append(args, "--shrink", "--emit-report", "saved")...)
	path := filepath.Join(dir, "saved", "report.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	regress := append(args, "--regressions", "saved")
	propertyError(t, dir, "existing destination", append(args, "--emit-report", "saved")...)
	propertyError(t, dir, "stale campaign report", "--property", "within", "--guide", "Bulk", "--regressions", "saved")
	toolsWrite(t, model, strings.Replace(campaignOrders, "n < 10", "n < 11", 1))
	propertyError(t, dir, "stale campaign report", regress...)
	toolsWrite(t, model, campaignOrders)
	for _, tc := range []struct{ prefix, want string }{
		{`{"other":1,`, "unknown JSON field"}, {`{"seed":1,`, "duplicate JSON key"}, {`{"seed":null,`, "null"},
	} {
		toolsWrite(t, path, tc.prefix+string(data[1:]))
		propertyError(t, dir, tc.want, regress...)
	}
	toolsWrite(t, path, strings.Replace(string(data), `"count":1`, `"count":2`, 1))
	propertyError(t, dir, "altered campaign report", regress...)
	// Re-signing a bad report cannot bypass accounting, strict decoding or
	// the ID-specific check of a representative beyond the first failure.
	for _, tc := range []struct {
		channel string
		alter   func(*campaignEvidence)
	}{
		{"--regressions", func(r *campaignEvidence) { r.Accepted++ }},
		{"--regressions", func(r *campaignEvidence) { r.Findings[1].Reduced.Choices[0].Value = 10 }},
		{"--corpus", func(r *campaignEvidence) {
			w := &r.Corpus[0].Witness
			w.Choices = append(w.Choices, w.Choices[0])
		}},
	} {
		var changed campaignEvidence
		if err := contract.DecodeStrict(data, &changed); err != nil {
			t.Fatal(err)
		}
		tc.alter(&changed)
		altered, err := campaignJSON(changed.CampaignReport)
		if err != nil {
			t.Fatal(err)
		}
		toolsWrite(t, path, string(altered))
		propertyError(t, dir, "REPLAY_DRIFT", append(args, tc.channel, "saved")...)
	}
}

func TestCampaignSelectorsAndLimits(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), `package bad
//go4t:campaign A
//go4t:check safe
//go4t:campaign Mismatch
//go4t:check safe
//go4t:check other
//go4t:guide Wrong
//go4t:maximize safe
//go4t:guide Arity
//go4t:target other
func safe(x Int) Bool { x > 0 }
func other(b Bool) Bool { b }
`)
	for _, tc := range []struct{ args, want string }{
		{"--campaign A --property safe", "exactly one"}, {"--campaign A --campaign A", "more than once"},
		{"--campaign A --max-findings 0", "--max-findings"}, {"--campaign A --max-findings 257", "--max-findings"},
		{"--campaign A --trials 0", "--trials"}, {"--campaign A --timeout -1s", "--timeout"},
		{"--campaign A --harvest more", "--harvest"}, {"--campaign A --corpus saved", "requires --guide"},
		{"--campaign A --guide=", "empty --guide"}, {"--campaign A --guide Wrong", "monomorphic Int metric"},
		{"--campaign A --guide missing", "missing //go4t:guide"}, {"--campaign A --guide Arity", "same parameters"},
		{"--campaign Mismatch", "same parameters"}, {"--campaign A --emit-witness out", "emit-witness"},
	} {
		propertyError(t, dir, tc.want, strings.Fields(tc.args)...)
	}
	for _, directives := range []string{
		"//go4t:check safe", "//go4t:campaign A requires", "//go4t:campaign A\n//go4t:check safe()",
		"//go4t:campaign A\n//go4t:check safe\n//go4t:check safe",
	} {
		toolsWrite(t, filepath.Join(dir, "model.gt"), "package bad\n"+directives+"\nfunc safe() Bool { true }\n")
		propertyError(t, dir, "//go4t:", "--campaign", "A")
	}
}
