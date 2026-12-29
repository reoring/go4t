package temporal

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRank(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "go4t")
	if out, err := exec.Command("go", "build", "-o", bin, "../..").CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, out)
	}
	if out, err := exec.Command(bin, "check", "rank.gt").CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("check rank.gt: %v\n%s", err, out)
	}
	out, err := exec.Command(bin, "test", "rank.gt").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "PASS testRankCompletionThroughRetries\n") {
		t.Fatalf("test rank.gt: %v\n%s", err, out)
	}
	t.Logf("go4t test rank.gt:\n%s", out)

	data, err := os.ReadFile("rank.gt")
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	for _, tc := range []struct{ law, before, after string }{
		{"rankNonincrease", "e == ObserveStopped && p == Requested", "e == ObserveStopped && (p == Requested || p == Durable)"},
		{"rankProgress", "else if p == Stopped", "else if p == Stopped || p == Durable"},
		{"rankEnabled", "if p == Released", "if p == Released || p == Durable"},
		{"rankTransitive", "Stopped => a == Durable", "Stopped => a == Requested || a == Durable"},
		{"rankRetry", "e == ObserveStopped && p == Requested", "p == Requested"},
		{"rankCredit", "if e == Advance", "if e == Advance || (e == ObserveStopped && p == Requested)"},
	} {
		t.Run(tc.law, func(t *testing.T) {
			if strings.Count(source, tc.before) != 1 {
				t.Fatalf("cannot isolate %q", tc.before)
			}
			path := filepath.Join(t.TempDir(), "rank.gt")
			mutant := strings.Replace(source, tc.before, tc.after, 1)
			if err := os.WriteFile(path, []byte(mutant), 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bin, "check", path)
			out, err := cmd.CombinedOutput()
			text := string(out)
			if err == nil || cmd.ProcessState.ExitCode() != 1 || strings.Count(text, ": law ") != 1 ||
				!strings.Contains(text, "law "+tc.law+": stuck normal forms differ") || !strings.Contains(text, "counterexample: ") {
				t.Fatalf("want a counterexample to %s alone: %v\n%s", tc.law, err, text)
			}
			t.Logf("go4t check: %v\n%s", err, text)
		})
	}
}
