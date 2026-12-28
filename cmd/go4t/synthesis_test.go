package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const partialPublish = `package publish
synth func canPublish(ready Bool, revoked Bool, confirmed Bool) Bool
law revokedNeverPublishes(r Bool, c Bool) { canPublish(r, true, c) == false }
law notReadyNeverPublishes(v Bool, c Bool) { canPublish(false, v, c) == false }
law unconfirmedNeverPublishes(r Bool, v Bool) { canPublish(r, v, false) == false }
`
const publishAllowed = `law readyPublishes() { canPublish(true, false, true) == true }`

func TestSynthesisPublishedGo(t *testing.T) {
	dir := toolsModule(t)
	input := toolsWrite(t, filepath.Join(dir, "policy.gt"), partialPublish+publishAllowed)
	output := filepath.Join(dir, "generated", "publish.gt")
	if _, stderr, status := toolsCommand(t, dir, "", "check", input); status == 0 || !strings.Contains(stderr, "go4t synth") {
		t.Fatalf("ordinary check accepted an unresolved function or gave no next step: %s", stderr)
	}
	stdout, stderr, status := toolsCommand(t, dir, "", "synth", input)
	if status != 0 || !strings.Contains(stderr, "SYNTHESIZED") {
		t.Fatalf("synth to stdout: %d %s", status, stderr)
	}
	for _, args := range [][]string{
		{"synth", input, "-o", output},
		{"check", output},
		{"build", "--emit-go", "core", "--package", "core", output},
	} {
		if out, err, code := toolsCommand(t, dir, "", args...); code != 0 || out != "" {
			t.Fatalf("%v: exit %d: %s %s", args, code, err, out)
		}
	}
	if got, err := os.ReadFile(output); err != nil || string(got) != stdout {
		t.Fatalf("file and stdout disagree: %v", err)
	}
	toolsWrite(t, filepath.Join(dir, "core", "publish_test.go"), `package core
import "testing"
func TestDecision(t *testing.T) {
 for i := 0; i < 8; i++ {
  if got := CanPublish(i&4 != 0, i&2 != 0, i&1 != 0); got != (i == 5) { t.Fatalf("%03b: got %v", i, got) }
 }
}`)
	cmd := exec.Command("go", "test", "./core")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Go export: %v\n%s", err, out)
	}
}

func TestSynthesisNeverPublishesFailedCandidate(t *testing.T) {
	dir := t.TempDir()
	dest := toolsWrite(t, filepath.Join(dir, "old.gt"), "previous")
	const conflict = `law mustPublish() { canPublish(true, true, true) == true }`
	for _, tt := range []struct{ extra, reason string }{
		{"", "UNDERSPECIFIED"},
		{conflict, "CONFLICT"},
		{publishAllowed + "\n" + conflict, "CONFLICT"},
		{publishAllowed + " proof { sample(1) }", "UNSUPPORTED"},
	} {
		input := toolsWrite(t, filepath.Join(dir, "policy.gt"), partialPublish+tt.extra)
		out, err, code := toolsCommand(t, dir, "", "synth", "-o", dest, input)
		if code == 0 || out != "" || !strings.Contains(err, tt.reason) {
			t.Fatalf("%s: exit %d, output %q, diagnostic %q", tt.reason, code, out, err)
		}
		if data, err := os.ReadFile(dest); err != nil || string(data) != "previous" {
			t.Fatalf("%s changed the destination: %q (%v)", tt.reason, data, err)
		}
	}
	input := toolsWrite(t, filepath.Join(dir, "complete.gt"), partialPublish+publishAllowed)
	alias := filepath.Join(dir, "alias.gt")
	if err := os.Link(input, alias); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{input, alias} {
		if _, err, code := toolsCommand(t, dir, "", "synth", input, "-o", path); code == 0 || !strings.Contains(err, "refusing") {
			t.Fatalf("overwriting input %s: %d %s", path, code, err)
		}
	}
}

func TestSynthesisUsesEmbeddedPrelude(t *testing.T) {
	dir := t.TempDir()
	shadow := filepath.Join(dir, "std", "prelude")
	if err := os.MkdirAll(shadow, 0o755); err != nil {
		t.Fatal(err)
	}
	toolsWrite(t, filepath.Join(shadow, "prelude.gt"), "broken local prelude")
	input := toolsWrite(t, filepath.Join(dir, "gate.gt"), `package gate
synth func allow(ready Bool, approved Bool) Bool
law notReady(a Bool) { allow(false, a) == false }
law notApproved(r Bool) { allow(r, false) == false }
law proceed() { allow(true, true) == true }
`)
	out, err, code := toolsCommand(t, dir, "", "synth", input)
	if code != 0 || out == "" {
		t.Fatalf("ambient source affected synthesis: exit %d: %s", code, err)
	}
}

func TestControllerPublicationCollision(t *testing.T) {
	dir := t.TempDir()
	path := toolsWrite(t, filepath.Join(dir, "reconciler.go"), "handwritten")
	if err := publishController(dir, map[string][]byte{"policy.gt": []byte("policy"), "reconciler.go": []byte("replacement")}); err == nil {
		t.Fatal("replaced user source")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "handwritten" {
		t.Fatalf("lost original: %s %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "policy.gt")); !os.IsNotExist(err) {
		t.Fatalf("partially published a package: %v", err)
	}
}
