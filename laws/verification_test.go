package laws

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A wide proof may need more work than a single normalization path. Each
// sibling still has to close, including the final case of a large match.
func TestVerificationLaws(t *testing.T) {
	for _, tc := range []struct{ file, before, after, law string }{
		{"verified-lifecycle/lifecycle.gt", "if _authorized(s.world) {\n    State(s.world{open: true}", "if _authorized(s.world) || s.observed == Unconfirmed {\n    State(s.world{open: true}", "noStaleGrantRetry"},
		{"verified-refinement/refinement.gt", "Cons(ReadPod, rest)", "[ReadPod, CheckGrant, ExecuteSQL, OpenConnection]", "sameObservations"},
		{"verified-refinement/refinement.gt", "Cons(ReadPod, rest)", "Cons(ReadPod, plan)", "noMoreCalls"},
	} {
		t.Run(tc.law, func(t *testing.T) {
			source, err := os.ReadFile(filepath.Join("..", "examples", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			if failures := CheckProgram(loadSource(t, string(source))); len(failures) != 0 {
				t.Fatal(failures)
			}
			mutant := strings.Replace(string(source), tc.before, tc.after, 1)
			failures := diagnosticsByLaw(t, loadSource(t, mutant))
			if failures[tc.law] == nil {
				t.Fatalf("undetected mutation: %v", failures)
			}
			assertNormalForms(t, failures[tc.law])
		})
	}
}
