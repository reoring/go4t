package main

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/reoring/go4t/internal/discovery"
	"github.com/reoring/go4t/verify/mutation"
)

func TestMutateMissingRequirement(t *testing.T) {
	dir := toolsModule(t)
	base, err := filepath.Abs("../../examples/counterexamples/seats")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		file    string
		outcome mutation.Outcome
		code    int
	}{{"weak.json", mutation.Survived, 1}, {"strong.json", mutation.Caught, 0}} {
		out, diag, code := toolsCommand(t, dir, "", "mutate", filepath.Join(base, "seats.gt"), "--plan", filepath.Join(base, tc.file), "--suggest-laws")
		var report struct {
			Results []struct {
				Outcome     mutation.Outcome  `json:"outcome"`
				Suggestions *discovery.Advice `json:"suggestions"`
			} `json:"results"`
		}
		if err := json.Unmarshal([]byte(out), &report); err != nil || code != tc.code || len(report.Results) != 1 || report.Results[0].Outcome != tc.outcome {
			t.Fatalf("%s: exit %d: %s %s", tc.file, code, out, diag)
		}
		a := report.Results[0].Suggestions
		if tc.outcome == mutation.Caught {
			if a != nil {
				t.Fatal("unexpected discovery for caught mutation")
			}
			continue
		}
		if a == nil || a.Verdict != "LOST" || a.Baseline == "" || a.Baseline == a.Variant {
			t.Fatalf("missing separation evidence: %s", out)
		}
		if !slices.ContainsFunc(a.Candidates, func(c discovery.Candidate) bool {
			return c.Formula == "free + used == 7" && c.Witness != nil && slices.Equal(c.Witness.Events, []string{"Retry"}) && c.Witness.Before == 7 && c.Witness.After == 8
		}) {
			t.Fatalf("missing conservation witness: %s", out)
		}
		t.Logf("%s: %s with %d checked separation candidates", tc.file, tc.outcome, len(a.Candidates))
	}
}
