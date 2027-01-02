package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestProbeInput(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "package.go"), "package empty\n")
	toolsWrite(t, filepath.Join(dir, "empty.amp"), "")
	for _, args := range [][]string{{"observe", ".", "--timeout", "0s"}, {"observe", ".", "--plan", "unused"}, {"amplify", "."}, {"amplify", ".", "--plan", "empty.amp"}} {
		if out, diag, code := toolsCommand(t, dir, "", args...); code == 0 || out != "" || !strings.Contains(diag, args[0]) {
			t.Fatalf("%v: %d %s %s", args, code, out, diag)
		}
	}
	out, diag, code := toolsCommand(t, dir, "", "observe", ".")
	var report struct{ Verdict string }
	if code != 1 || diag != "" || json.Unmarshal([]byte(out), &report) != nil || report.Verdict != "UNKNOWN" {
		t.Fatalf("empty package: %d %s %s", code, out, diag)
	}
}
