package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify"
)

func TestShrinkProgressReplay(t *testing.T) {
	dir := toolsModule(t)
	file := toolsWrite(t, filepath.Join(dir, "gate.gt"), progressGate)
	before, raw := progressCLI(t, dir, verify.Counterexample, 1, "gate.gt", "--progress", "Drain")
	toolsWrite(t, filepath.Join(dir, "loop.json"), raw)
	args := []string{"shrink", "gate.gt", "--progress", "Drain", "--witness", "loop.json"}
	stdout, diag, code := toolsCommand(t, dir, "", append(args, "--emit-witness", "out")...)
	var r verification.ProgressReduction
	if err := json.Unmarshal([]byte(stdout), &r); err != nil || code != 0 || !r.Minimal || r.Failure.Kind != "LIVELOCK" || r.Original != before.TraceDigest || r.Report.Witness == nil || len(r.Report.Witness.Loop) != 1 {
		t.Fatalf("exit=%d %v: %s %s", code, err, stdout, diag)
	}
	after, _ := progressCLI(t, dir, verify.Counterexample, 1, "gate.gt", "--progress", "Drain", "--replay", "out/witness.json")
	if after.Subject != before.Subject || after.TraceDigest != r.Report.TraceDigest || after.Coverage != nil {
		t.Fatalf("replay scope drift: %+v", after)
	}
	for _, bad := range [][]string{{"--fairness", "declared"}, {"--invariant", "safe"}, {"--budget", "1"}, {"--states", "100"}} {
		if _, _, code := toolsCommand(t, dir, "", append(args, bad...)...); code == 0 {
			t.Fatalf("unexpected success: %q", bad)
		}
	}
	toolsWrite(t, file, progressGate+"\n// new build\n")
	if _, _, code := toolsCommand(t, dir, "", append(args, "--emit-witness", "stale")...); code == 0 {
		t.Fatal("accepted different source")
	}
	if _, err := os.Stat(filepath.Join(dir, "stale")); !os.IsNotExist(err) {
		t.Fatal("published unconfirmed evidence")
	}
}
