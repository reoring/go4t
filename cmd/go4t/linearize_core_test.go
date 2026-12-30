package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/linear"
)

func TestLinearizeCoreImpossibleBalance(t *testing.T) {
	dir := toolsModule(t)
	fixture := filepath.Join("..", "..", "examples", "counterexamples", "reservation")
	model, err := os.ReadFile(filepath.Join(fixture, "reservation.gt"))
	if err != nil {
		t.Fatal(err)
	}
	history, err := os.ReadFile(filepath.Join(fixture, "double-charge.json"))
	if err != nil {
		t.Fatal(err)
	}
	modelPath := toolsWrite(t, filepath.Join(dir, "model.gt"), string(model))
	r, out := linearizeCLI(t, dir, string(history), linear.NonLinearizable, "--shrink", "core", "--emit-evidence", "review")
	if r.Core == nil || !r.Core.Minimal || !slices.Equal(r.Core.Required, []uint64{4}) || len(r.Core.Necessity) != 1 ||
		r.Core.Necessity[4] == nil || len(r.Core.Necessity[4]) != 0 || r.CoreChecked || !contract.ValidSHA256(r.CoreDigest) || r.Prefix != 0 {
		t.Fatalf("expected a single impossible balance with an explicit empty order: %s", out)
	}
	path := filepath.Join(dir, "review", "evidence.json")
	if data, err := os.ReadFile(path); err != nil || string(data) != out || strings.Contains(out, `"output"`) {
		t.Fatalf("evidence differs from the report or includes observations: %s %v", data, err)
	}
	check := func(args ...string) (string, string, int) {
		cmd := []string{"linearize", "model.gt", "--history", "history.json", "--check-core", "review"}
		return toolsCommand(t, dir, "", append(cmd, args...)...)
	}
	checked, diag, status := check()
	var replay verification.LinearReport
	if status != 0 || contract.DecodeStrict([]byte(checked), &replay) != nil || !replay.CoreChecked || replay.Scope != verify.Tested ||
		replay.Outcome != linear.NonLinearizable || replay.CoreDigest != r.CoreDigest || replay.Failure == nil || *replay.Failure != *r.Failure {
		t.Fatalf("recheck exit %d: %s %s", status, checked, diag)
	}
	reject := func(reason string, args ...string) {
		t.Helper()
		if got, diag, status := check(args...); status != 1 || got != "" || !strings.Contains(diag, reason) {
			t.Fatalf("expected rejection %q: exit %d: %s %s", reason, status, got, diag)
		}
	}
	reject("cannot be combined", "--shrink", "prefix")
	reject("cannot be combined", "--emit-evidence", "new")
	reject("same model, history and limits", "--configs", "100001")
	reject("same model, history and limits", "--timeout", "31s")
	toolsWrite(t, modelPath, string(model)+"\n")
	reject("same model, history and limits")
	toolsWrite(t, modelPath, string(model))
	historyPath := toolsWrite(t, filepath.Join(dir, "history.json"), string(history)+"\n")
	reject("same model, history and limits")
	toolsWrite(t, historyPath, string(history))
	for _, bad := range []string{
		strings.Replace(out, `"minimal":true`, `"minimal":false`, 1),
		strings.Replace(out, `"minimal":true`, `"minimal":true,"minimal":true`, 1),
		strings.Replace(out, `"minimal":true`, `"minimal":true,"other":1`, 1),
		strings.Replace(out, `"4":[]`, `"4":null`, 1),
	} {
		toolsWrite(t, path, bad)
		reject("expected complete conflict core evidence")
	}
	for _, pin := range []string{r.Subject, r.Protocol, r.CoreDigest, r.HistoryDigest} {
		toolsWrite(t, path, strings.Replace(out, pin, strings.Repeat("0", 64), 1))
		reject("stale or altered")
	}
	// Even a self-consistent envelope cannot certify an invented call.
	r.Core.Necessity[4] = []uint64{999}
	payload, err := json.Marshal(linear.Core{Result: r.Result, CoreEvidence: *r.Core})
	if err != nil {
		t.Fatal(err)
	}
	r.CoreDigest = contract.Fingerprint(r.Subject, r.Protocol, r.HistoryDigest, string(payload))
	forged, err := abstractJSON(r)
	if err != nil {
		t.Fatal(err)
	}
	toolsWrite(t, path, string(forged))
	reject("unknown or repeated call ID 999")
}

func TestLinearizeCoreCutoffAndPending(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), linearCounter)
	const history = `[{"id":71,"invoke":1,"return":2,"input":"Add","output":0},
		{"id":13,"invoke":3,"return":4,"input":"Read","output":0}]`
	const pending = `[{"id":71,"invoke":1,"input":"Add"},
		{"id":13,"invoke":3,"return":4,"input":"Read","output":1}]`
	legal, out := linearizeCLI(t, dir, pending, linear.Linearizable, "--shrink", "core")
	if legal.Core != nil || !slices.Equal(legal.Order, []uint64{71, 13}) {
		t.Fatal(out)
	}
	for _, tc := range []struct {
		flag, limit string
		outcome     linear.Outcome
	}{
		{"--configs", "1", linear.Bounded},
		{"--configs", "2", linear.NonLinearizable},
		{"--timeout", "1ns", linear.Bounded},
	} {
		r, out := linearizeCLI(t, dir, history, tc.outcome, "--shrink", "core", tc.flag, tc.limit, "--emit-evidence", "incomplete")
		if _, err := os.Stat(filepath.Join(dir, "incomplete")); !os.IsNotExist(err) || r.CoreDigest != "" || r.Reason == "" {
			t.Fatalf("incomplete search published evidence: %s", out)
		}
		if tc.outcome == linear.NonLinearizable {
			if r.Core == nil || r.Core.Minimal || r.Core.Necessity != nil || !slices.Equal(r.Core.Required, []uint64{71, 13}) {
				t.Fatalf("lost known conflict or claimed minimality: %s", out)
			}
		} else if r.Core != nil {
			t.Fatalf("claimed an unconfirmed conflict: %s", out)
		}
	}
}
