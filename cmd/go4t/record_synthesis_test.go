package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const webInput = `package profile

type Observation = { suspended: Bool, databaseReady: Bool, secretReady: Bool }
type Intent = Pause | WaitDatabase | WaitSecret | Maintain
synth func intent(o Observation) Intent

law suspended(obs Observation) requires obs.suspended { intent(obs) == Pause }
law needDatabase(x Observation) requires !x.suspended requires !x.databaseReady { intent(x) == WaitDatabase }
law needSecret(x Observation) requires !x.suspended requires x.databaseReady requires !x.secretReady { intent(x) == WaitSecret }
`

const canMaintain = `law maintain(x Observation) requires !x.suspended requires x.databaseReady requires x.secretReady { intent(x) == Maintain }`

func TestRecordSynthesisGoAPI(t *testing.T) {
	dir := toolsModule(t)
	input := toolsWrite(t, filepath.Join(dir, "input.gt"), webInput+canMaintain)
	for _, args := range [][]string{
		{"synth", input, "-o", "generated.gt"},
		{"check", "generated.gt"},
		{"build", "--emit-go", "profile", "--package", "profile", "generated.gt"},
	} {
		if out, stderr, status := toolsCommand(t, dir, "", args...); status != 0 {
			t.Fatalf("%v: %s%s", args, out, stderr)
		}
	}
	toolsWrite(t, filepath.Join(dir, "profile", "intent_test.go"), `package profile
import "testing"
func TestInputs(t *testing.T) {
 want := [...]Intent{IntentWaitDatabase, IntentWaitDatabase, IntentWaitSecret, IntentMaintain, IntentPause, IntentPause, IntentPause, IntentPause}
 for i, expected := range want {
  in := Observation{Suspended: i&4 != 0, DatabaseReady: i&2 != 0, SecretReady: i&1 != 0}
  if got := IntentFn(in); got != expected { t.Errorf("%+v: got %v, want %v", in, got, expected) }
 }
}`)
	cmd := exec.Command("go", "test", "./profile")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Go record API: %v\n%s", err, out)
	}
}

func TestRecordSynthesisDiagnostics(t *testing.T) {
	dir := t.TempDir()
	conflict := strings.Replace(webInput, "requires x.databaseReady ", "", 1)
	for _, tc := range []struct{ source, outcome string }{
		{webInput, "UNDERSPECIFIED"},
		{conflict + canMaintain, "CONFLICT"},
		{conflict, "CONFLICT"},
	} {
		input := toolsWrite(t, filepath.Join(dir, "input.gt"), tc.source)
		dest := filepath.Join(dir, "generated.gt")
		out, err, status := toolsCommand(t, dir, "", "synth", input, "-o", dest)
		if status == 0 || out != "" || !strings.Contains(err, tc.outcome) || !strings.Contains(err, "secretReady") || !strings.Contains(err, "databaseReady") {
			t.Fatalf("expected named witness for %s: %d %s %s", tc.outcome, status, out, err)
		}
		if _, err := os.Stat(dest); !os.IsNotExist(err) {
			t.Fatalf("failed synthesis published a file: %v", err)
		}
	}
}
