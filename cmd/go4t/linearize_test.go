package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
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

const linearCounter = `package counter
type State = State{value: Int}
type Operation = Add | Read
func initial() State { State(0) }
func apply(s State, op Operation) (State, Int) {
  match op {
    Add => (State(s.value + 1), s.value)
    Read => (s, s.value)
  }
}
`

func linearizeCLI(t *testing.T, dir, history string, want linear.Outcome, args ...string) (verification.LinearReport, string) {
	t.Helper()
	toolsWrite(t, filepath.Join(dir, "history.json"), history)
	command := append([]string{"linearize", "model.gt", "--history", "history.json"}, args...)
	out, diag, status := toolsCommand(t, dir, "", command...)
	var r verification.LinearReport
	code := 1
	if want == linear.Linearizable {
		code = 0
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || status != code || r.Outcome != want {
		t.Fatalf("%v: want %s/%d, got exit %d (%v): %s %s", command, want, code, status, err, diag, out)
	}
	if r.Scope != verify.Tested || !contract.ValidSHA256(r.Subject) || !contract.ValidSHA256(r.Protocol) ||
		r.HistoryDigest != fmt.Sprintf("%x", sha256.Sum256([]byte(history))) || r.Work > r.Configs {
		t.Fatalf("wrong scope, attribution or budget: %s", out)
	}
	if (r.Failure != nil) != (want == linear.NonLinearizable) || strings.Contains(diag+out, "PRIVATE_VALUE") {
		t.Fatalf("misattributed violation or leaked observation: %s %s", out, diag)
	}
	return r, out
}

func TestLinearizeOrdersAndPending(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), linearCounter)
	const overlap = `[{"id":4,"client":1,"invoke":1,"return":4,"input":"Read","output":1},
		{"id":5,"client":1,"invoke":2,"return":3,"input":"Add","output":0}]`
	r, out := linearizeCLI(t, dir, overlap, linear.Linearizable)
	if !slices.Equal(r.Order, []uint64{5, 4}) {
		t.Fatal(out)
	}
	// The first pending Add is required; the second cannot affect the read.
	const pending = `[{"id":7,"client":1,"invoke":1,"input":"Add"},
		{"id":8,"client":1,"invoke":2,"return":3,"input":"Read","output":1},
		{"id":9,"client":2,"invoke":4,"input":"Add"}]`
	p, out := linearizeCLI(t, dir, pending, linear.Linearizable)
	if !slices.Equal(p.Order, []uint64{7, 8}) || r.Subject != p.Subject || r.HistoryDigest == p.HistoryDigest {
		t.Fatal(out)
	}
}

func TestLinearizePrefixAndBudget(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), linearCounter)
	const history = `[{"id":3,"client":2,"invoke":8,"return":9,"input":"Read","output":1},
		{"id":1,"client":1,"invoke":1,"return":2,"input":"Add","output":0},
		{"id":2,"client":2,"invoke":4,"return":7,"input":"Read","output":9007199254740993}]`
	r, out := linearizeCLI(t, dir, history, linear.NonLinearizable, "--shrink", "prefix", "--emit-evidence", "result")
	if r.Prefix != 7 || r.PrefixOutcome != linear.NonLinearizable || !r.Failure.Valid() ||
		r.Failure.Kind != "NO_LINEARIZATION" || strings.Contains(out, "9007199254740993") {
		t.Fatal(out)
	}
	path := filepath.Join(dir, "result", "evidence.json")
	if data, err := os.ReadFile(path); err != nil || string(data) != out {
		t.Fatalf("published evidence differs: %s %v", data, err)
	}
	_, diag, code := toolsCommand(t, dir, "", "linearize", "model.gt", "--history", "history.json", "--emit-evidence", "result")
	if data, err := os.ReadFile(path); err != nil || string(data) != out || code == 0 || !strings.Contains(diag, "refusing to replace") {
		t.Fatalf("existing evidence was not protected: %s %v", diag, err)
	}
	// Only the root and the state after Add are needed to refute the full
	// history. One more configuration cannot certify the earliest response.
	short, out := linearizeCLI(t, dir, history, linear.NonLinearizable, "--shrink", "prefix", "--configs", "3")
	if short.Prefix != 0 || short.PrefixOutcome != linear.Bounded || short.Work != 3 ||
		short.Subject == r.Subject || *r.Failure != *short.Failure {
		t.Fatal(out)
	}
	cut, out := linearizeCLI(t, dir, history, linear.Bounded, "--shrink", "prefix", "--configs", "1", "--emit-evidence", "incomplete")
	if _, err := os.Stat(filepath.Join(dir, "incomplete")); !os.IsNotExist(err) || cut.Prefix != 0 || cut.PrefixOutcome != "" || cut.Work != 1 {
		t.Fatal(out)
	}
	timed, out := linearizeCLI(t, dir, history, linear.Bounded, "--timeout", "1ns")
	if !timed.WorkIncomplete || timed.Prefix != 0 {
		t.Fatal(out)
	}
}

func TestLinearizeInvalidHistory(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), linearCounter)
	for _, history := range []string{
		`[{"id":1,"invoke":1,"input":"Read","return":2}]`,
		`[{"id":1,"invoke":1,"input":"Read","output":0}]`,
		`[{"id":1,"invoke":1,"input":"Read","return":null,"output":null}]`,
		`[{"id":1,"invoke":1,"input":"Read","return":2,"output":false}]`,
		`[{"id":1,"invoke":1,"input":"Read","return":2,"output":9223372036854775808}]`,
		`[{"id":1,"invoke":1,"input":"PRIVATE_VALUE"}]`,
		`[{"id":1,"invoke":1,"input":"Read","PRIVATE_VALUE":1}]`,
		`[{"id":1,"invoke":1,"input":"Read","\u0069d":2}]`,
		`[{"id":1,"invoke":1,"Input":"Read"}]`,
		`[{"id":1,"invoke":1,"input":"Read","return":2,"output":0},{"id":2,"invoke":2,"input":"Add"}]`,
		`[] []`,
	} {
		if r, out := linearizeCLI(t, dir, history, linear.Invalid); r.Work != 0 || r.Reason == "" {
			t.Fatalf("%s: %s", history, out)
		}
	}
}

func TestLinearizeReplyProfiles(t *testing.T) {
	dir := toolsModule(t)
	const model = `package sample
type State = Ready
type Operation = Send | Read
%s
func initial() State { Ready }
func apply(s State, op Operation) (State, %s) {
  match op {
    Send => (s, %s)
    Read => (s, %s)
  }
}
`
	const history = `[{"id":1,"client":3,"invoke":1,"return":2,"input":"Send","output":%s},
		{"id":2,"client":3,"invoke":3,"return":4,"input":"Read","output":%s}]`
	for _, tc := range []struct{ decl, reply, send, read, ack, value, invalid string }{
		{"", "Bool", "true", "false", `true`, `false`, `0`},
		{"type ResultCode = Accepted | Refused", "ResultCode", "Accepted", "Refused", `"Accepted"`, `"Refused"`, `"ResultCodeRefused"`},
		{"type Reply = OK | Value(Int)", "Reply", "OK", "Value(9007199254740993)", `{"tag":"OK"}`, `{"tag":"Value","value":9007199254740993}`, `{"tag":"Value"}`},
	} {
		toolsWrite(t, filepath.Join(dir, "model.gt"), fmt.Sprintf(model, tc.decl, tc.reply, tc.send, tc.read))
		linearizeCLI(t, dir, fmt.Sprintf(history, tc.ack, tc.value), linear.Linearizable)
		linearizeCLI(t, dir, fmt.Sprintf(history, tc.ack, tc.invalid), linear.Invalid)
		if tc.reply == "Reply" {
			linearizeCLI(t, dir, fmt.Sprintf(history, `{"tag":"OK","value":0}`, tc.value), linear.Invalid)
			linearizeCLI(t, dir, fmt.Sprintf(history, tc.ack, `{"tag":"Value","value":9007199254740992}`), linear.NonLinearizable)
		}
	}
}

func TestLinearizeRejectsUnsupportedModels(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "history.json"), `[]`)
	const model = `package sample
type State = %s
type Operation = %s
func initial() State { %s }
func apply(s State, op Operation) (State, %s) { (s, %s) }
`
	for _, tc := range []struct{ state, op, initial, reply, result, want string }{
		{"Ready", "Put(Int)", "Ready", "Int", "0", "nullary Operation"},
		{"Box(List[Int])", "Read", "Box([1])", "Int", "0", "comparable State"},
		{"Ready", "Read", "Ready", "String", `"data"`, "reply enum"},
	} {
		toolsWrite(t, filepath.Join(dir, "model.gt"), fmt.Sprintf(model, tc.state, tc.op, tc.initial, tc.reply, tc.result))
		out, diag, code := toolsCommand(t, dir, "", "linearize", "model.gt", "--history", "history.json")
		if code == 0 || out != "" || !strings.Contains(diag, tc.want) {
			t.Fatalf("expected %s diagnostic: %s %s", tc.want, out, diag)
		}
	}
}
