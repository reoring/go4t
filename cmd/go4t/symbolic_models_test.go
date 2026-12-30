package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/verify"
)

// Bind the PoC switches at the entry points. Neither the hand-written
// projections nor any of the experimental proof tactics are available.
func TestSymbolicDetailModels(t *testing.T) {
	generation, _, _ := strings.Cut(cegarSource(t, "abstraction/generation/model.gt"), "// Compressed histories")
	generation = strings.Replace(generation, "func initial(g Int)", "func startAt(g Int)", 1) + "\nfunc initial() State { startAt(0) }\n"
	wide := strings.NewReplacer("sent: Bool}", "sent: Bool, ticks: Int, mark: Bool}", "State(g, 0, false, false, false)", "State(g, 0, false, false, false, 0, false)", "Revoke => s{revoked: true}", "Revoke => s{revoked: true, ticks: s.ticks + 1}", "Deliver => s{pending: false,", "Deliver => s{pending: false, mark: !s.mark,").Replace(generation)
	history, _, _ := strings.Cut(cegarSource(t, "abstraction/cegar/model.gt"), "// Bad is always visible")
	controller, _, _ := strings.Cut(cegarSource(t, "symbolic/controller/model.gt"), "// Compress Observe")
	for _, tc := range []struct{ name, source, healthy, mutant, word string }{
		{"generation", generation, "false", "true", "Issue Advance Deliver"},
		{"wide", wide, "false", "true", "Issue Advance Deliver"},
		{"history", history, "false", "true", "Issue Revoke Deliver"},
		{"uid", controller, "Correct", "MissingUID", "Observe Dispatch Recreate Arrive"},
		{"version", controller, "Correct", "MissingVersion", "Observe Dispatch Advance Arrive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := toolsModule(t)
			file := filepath.Join(dir, "model.gt")
			model := func(fault string) string {
				return strings.Replace(tc.source, "func step(", "func apply(", 1) + "\nfunc step(s State, e Event) State { apply(s, e, " + fault + ") }\n"
			}
			toolsWrite(t, file, model(tc.healthy))
			r := cegarCLI(t, dir, verify.Proved, "model.gt", "--emit-proof", "proof")
			if out, err, code := toolsCommand(t, dir, "", "check", "proof"); code != 0 {
				t.Fatal(out, err)
			}
			if _, err := os.Stat(filepath.Join(dir, "proof", r.ProofFile)); err != nil {
				t.Fatal(err)
			}
			toolsWrite(t, file, model(tc.mutant))
			bad := cegarCLI(t, dir, verify.Counterexample, "model.gt")
			if !slices.Equal(*bad.Events, strings.Fields(tc.word)) {
				t.Fatalf("counterexample %v", *bad.Events)
			}
			t.Logf("region=%s branches=%d mutant=%v", r.Proof.Region, r.Proof.Branches, *bad.Events)
		})
	}
}
