package history_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Generate and import the bindings as an application outside both
// go4t modules. No generated sources need to exist in the checkout.
func newConsumer(t *testing.T, dir string) (policies, cli string, run func(string, string, ...string) []byte) {
	t.Helper()
	controller, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 165*time.Second)
	t.Cleanup(cancel)
	run = func(wd, program string, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(ctx, program, args...)
		cmd.Dir = wd
		cmd.Env = append(cmd.Environ(), "GOWORK=off")
		cmd.WaitDelay = 3 * time.Second
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", cmd, err, out)
		}
		if len(out) != 0 {
			t.Logf("%s\n%s", cmd, out)
		}
		return out
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		data, err := os.ReadFile(filepath.Join(controller, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run(dir, "go", "mod", "edit", "-module=example.org/consumer",
		"-require=github.com/reoring/go4t/controller@v0.0.0",
		"-replace=github.com/reoring/go4t="+filepath.Dir(controller),
		"-replace=github.com/reoring/go4t/controller="+controller)

	cli = filepath.Join(t.TempDir(), "go4t")
	run(controller, "go", "build", "-o", cli, "github.com/reoring/go4t/cmd/go4t")
	if assets := os.Getenv("KUBEBUILDER_ASSETS"); assets != "" && !filepath.IsAbs(assets) {
		abs, err := filepath.Abs(assets)
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("KUBEBUILDER_ASSETS", abs)
	}
	return filepath.Join(controller, "example", "policies"), cli, run
}

func TestHistoryConsumer(t *testing.T) {
	dir := t.TempDir()
	policies, cli, run := newConsumer(t, dir)
	before := filepath.Join(policies, "publication")
	after := filepath.Join(policies, "publication-revoke")
	generate := func(input, name string) {
		t.Helper()
		run(dir, cli, "controller", filepath.Join(input, "requirements.gt"), "--machine-binding", filepath.Join(input, "binding.json"), "-o", name)
	}
	generate(before, "publication")
	generate(after, "revocable")
	generate(filepath.Join(policies, "configmap"), "configmap")
	const notice = `{"kind":"Notice","plural":"notices","events":{"Approve":"X","Publish":"Y"}}`
	if err := os.WriteFile(filepath.Join(dir, "notice.json"), []byte(notice), 0o600); err != nil {
		t.Fatal(err)
	}
	run(dir, cli, "controller", filepath.Join(before, "requirements.gt"), "--machine-binding", "notice.json", "-o", "notice")
	const swapped = `{"kind":"Publication","plural":"publications","events":{"Approve":"P","Publish":"A"}}`
	if err := os.WriteFile(filepath.Join(dir, "swapped.json"), []byte(swapped), 0o600); err != nil {
		t.Fatal(err)
	}
	run(dir, cli, "controller", filepath.Join(before, "requirements.gt"), "--machine-binding", "swapped.json", "-o", "swapped")

	if err := os.CopyFS(dir, os.DirFS("testdata/consumer")); err != nil {
		t.Fatal(err)
	}
	run(dir, "go", "test", "-count=1", "-v", "-timeout=90s", ".")
	if os.Getenv("KUBEBUILDER_ASSETS") != "" {
		out := run(dir, cli, "diff",
			"--before", filepath.Join(before, "requirements.gt"), "--before-binding", filepath.Join(before, "binding.json"),
			"--after", filepath.Join(after, "requirements.gt"), "--after-binding", filepath.Join(after, "binding.json"),
			"--before-objects", "before.json", "--after-objects", "after.json", "--json")
		checkUpgradeReport(t, out)
	}
}

func checkUpgradeReport(t *testing.T, out []byte) {
	t.Helper()
	type issue struct{ Reason string }
	type direction struct {
		Compatible *bool
		Stored     struct {
			Checked, Incompatible int
			Findings              []struct {
				Namespace, Name string
				Issues          []issue
			}
		}
	}
	var report struct {
		Version            int
		Profile            string
		Backward, Rollback direction
	}
	if err := json.Unmarshal(out, &report); err != nil {
		t.Fatal(err)
	}
	if report.Profile != "history-api" || report.Version != 1 {
		t.Fatalf("unexpected diff profile %q version %d", report.Profile, report.Version)
	}
	back, rollback := report.Backward, report.Rollback
	if back.Compatible == nil || !*back.Compatible || back.Stored.Checked != 1 || back.Stored.Incompatible != 0 || len(back.Stored.Findings) != 0 {
		t.Fatalf("expected a compatible upgrade for the saved A: %s", out)
	}
	if rollback.Compatible == nil || *rollback.Compatible || rollback.Stored.Checked != 1 || rollback.Stored.Incompatible != 1 {
		t.Fatalf("expected an incompatible rollback for the saved AR: %s", out)
	}
	findings := rollback.Stored.Findings
	if len(findings) != 1 || findings[0].Namespace != "default" || findings[0].Name != "upgrade" ||
		!slices.Contains(findings[0].Issues, issue{Reason: "CODE_REMOVED"}) {
		t.Fatalf("missing CODE_REMOVED for default/upgrade: %+v", findings)
	}
}
