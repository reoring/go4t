package release_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"testing"

	"example.org/consumer/model"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/reach"
)

func checkWorld(t *testing.T, dir, evidence string) reach.Report {
	t.Helper()
	cli := os.Getenv("GO4T_TEST_CLI")
	if out, err := exec.CommandContext(t.Context(), cli, "check", dir).CombinedOutput(); err != nil {
		t.Fatalf("%s check: %v\n%s", dir, err, out)
	}
	cmd := exec.CommandContext(t.Context(), cli, "explore", dir, "--reach", "Release", "--emit-evidence", evidence)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1 || !json.Valid(out)) {
		t.Fatalf("%s: %v: %s", dir, err, out)
	}
	var report reach.Report
	must(t, json.Unmarshal(out, &report))
	if report.Traversal != verify.Exhaustive || report.Success() != (err == nil) {
		t.Fatalf("%s incomplete or inconsistent: %s", dir, out)
	}
	return report
}

// One checked v5 source, never a handwritten transition table. Keep each
// model and its report next to the generated consumer in -artifacts output.
func TestReleaseSystem(t *testing.T) {
	cli := os.Getenv("GO4T_TEST_CLI")
	// Neither run sees the CLI reference outcomes. Check every candidate,
	// including the ones rejected by replay, in a fixed-contract compilation.
	limits := verify.Limits{States: 100000, Depth: -1}
	base, err := discover(t.Context(), catalogue(false), limits)
	must(t, err)
	choices := catalogue(true)
	extended, err := discover(t.Context(), choices, limits)
	must(t, err)
	reference := make(map[candidate]reach.Report)
	var raw, installed reach.Report
	for _, c := range choices {
		name := profile(c)
		dir := "world/" + name
		must(t, os.CopyFS(dir, os.DirFS("system")))
		source := fmt.Sprintf("package system\n\nfunc contract() Contract {\n  %s\n}\n", c)
		must(t, os.WriteFile(dir+"/contract.gt", []byte(source), 0600))
		report := checkWorld(t, dir, "evidence/"+name)
		reference[c] = report
		denied := c.Guard == model.GuardDenyAll
		for site, violated := range map[string]bool{"wrongArtifact": !denied && c.Lock == model.LockMutable, "stranded": !c.Reserve, "staleCommit": !denied && c.Guard != model.GuardSameGrant} {
			r := report.Sites["unreachable "+site]
			if violated {
				if r.Status != reach.Violated || r.Witness == nil || len(r.Witness.Events) == 0 {
					t.Fatalf("%s missing %s counterexample: %+v", dir, site, r)
				}
			} else if r.Status != reach.Satisfied || r.Hits != 0 {
				t.Fatalf("%s violated %s: %+v", dir, site, r)
			}
		}
		for _, site := range []string{"published", "republished"} {
			r := report.Sites["reachable "+site]
			if denied {
				if r.Status != reach.Violated || r.Hits != 0 || r.Witness != nil {
					t.Fatalf("%s: denial credited as %s", dir, site)
				}
				continue
			}
			if r.Status != reach.Reached || r.Witness == nil || len(r.Witness.Events) == 0 || r.Witness.Events[len(r.Witness.Events)-1] != "Commit" {
				t.Fatalf("%s missing %s: %+v", dir, site, r)
			}
		}
		if name == "live-only" {
			path := report.Sites["unreachable staleCommit"].Witness.Events
			if !slices.Equal(path, []string{"Approve", "Publish", "Observe", "Send", "Withdraw", "Approve", "Publish", "Commit"}) {
				t.Fatalf("want reauthorization of a stale send, got %v", path)
			}
		}
		if name == "raw" {
			raw = report
		}
		if name == "installed" {
			installed = report
		}
		t.Logf("%s: %s states=%d edges=%d identity=%s withdrawal-slot=%s stale-commit=%s publication=%s", name, report.Traversal, report.States, report.Edges, report.Sites["unreachable wrongArtifact"].Status, report.Sites["unreachable stranded"].Status, report.Sites["unreachable staleCommit"].Status, report.Sites["reachable published"].Status)
	}
	checkDiscovery(t, "original", base, catalogue(false), reference, model.LockImmutable)
	checkDiscovery(t, "extended", extended, choices, reference, model.LockWhileApproved)
	// A restart can forget a local read, not a create request already sent.
	path := installed.Sites["unreachable staleCommit"].Witness.Events
	i := slices.Index(path, "Send")
	if i < 0 {
		t.Fatalf("no sent operation: %v", path)
	}
	path = slices.Insert(slices.Clone(path), i+1, "Restart")
	data, err := json.Marshal(verify.Report{Verdict: verify.Counterexample, Events: path})
	must(t, err)
	must(t, os.WriteFile("world/restart.json", data, 0600))
	for _, name := range []string{"installed", "fenced"} {
		out, err := exec.CommandContext(t.Context(), cli, "explore", "world/"+name, "--invariant", "safe", "--replay", "world/restart.json").CombinedOutput()
		var result verify.Report
		var exit *exec.ExitError
		// Both TESTED and COUNTEREXAMPLE are non-success verification exits.
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || json.Unmarshal(out, &result) != nil {
			t.Fatalf("%s replay: %v %s", name, err, out)
		}
		if name == "installed" {
			if result.Verdict != verify.Counterexample || !slices.Equal(result.Events, path) {
				t.Fatalf("lost pending send: %s", out)
			}
		} else if result.Verdict != verify.Tested {
			t.Fatalf("fenced replay: %s", out)
		}
		must(t, os.WriteFile("world/"+name+"/restart.json", out, 0600))
	}
	t.Run("ReplayAPI", func(t *testing.T) { replayRelease(t, raw, installed) })
}
