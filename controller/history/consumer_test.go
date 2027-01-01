package history_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Generate and import all three bindings as an application outside both
// go4t modules. No generated sources need to exist in the checkout.
func TestHistoryConsumer(t *testing.T) {
	controller, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 165*time.Second)
	defer cancel()
	run := func(wd, program string, args ...string) {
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

	cli := filepath.Join(dir, "go4t")
	run(controller, "go", "build", "-o", cli, "github.com/reoring/go4t/cmd/go4t")
	policies := filepath.Join(controller, "example", "policies")
	for _, name := range []string{"publication", "configmap"} {
		input := filepath.Join(policies, name)
		run(dir, cli, "controller", filepath.Join(input, "requirements.gt"), "--machine-binding", filepath.Join(input, "binding.json"), "-o", name)
	}
	const notice = `{"kind":"Notice","plural":"notices","events":{"Approve":"X","Publish":"Y"}}`
	if err := os.WriteFile(filepath.Join(dir, "notice.json"), []byte(notice), 0o600); err != nil {
		t.Fatal(err)
	}
	run(dir, cli, "controller", filepath.Join(policies, "publication", "requirements.gt"), "--machine-binding", "notice.json", "-o", "notice")

	if err := os.CopyFS(dir, os.DirFS("testdata/consumer")); err != nil {
		t.Fatal(err)
	}
	if assets := os.Getenv("KUBEBUILDER_ASSETS"); assets != "" && !filepath.IsAbs(assets) {
		abs, err := filepath.Abs(assets)
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("KUBEBUILDER_ASSETS", abs)
	}
	run(dir, "go", "test", "-count=1", "-v", "-timeout=90s", ".")
}
