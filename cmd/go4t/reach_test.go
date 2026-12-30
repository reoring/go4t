package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/reach"
)

const reachPublicationModel = `package publication
//go4t:scenario Race safe
//go4t:at 1 approve Approve
//go4t:at 1 publish Publish fault
//go4t:reach Publication
//go4t:reachable published
//go4t:unreachable unsafe
//go4t:always published approved
//go4t:alwaysOrUnreachable unsafe safe
//go4t:sometimes approved published
//go4t:occurs Publish
//go4t:allowed allowed
//go4t:taken credited
//go4t:progress Delivery
//go4t:when approved
//go4t:eventually published
//go4t:weak Publish

type State = Waiting | Authorized | Live | Broken deriving Eq, Debug
type Event = Approve | Publish | Disabled deriving Eq, Debug
func initial() State { Waiting }
func allowed(s State, e Event) Bool { e != Disabled }
func credited(s State, e Event, after State) Bool { s != after }
func approved(s State) Bool { s == Authorized || s == Live }
func published(s State) Bool { s == Live || s == Broken }
func unsafe(s State) Bool { s == Broken }
func safe(s State) Bool { s != Broken }
func step(s State, e Event) State {
  if e == Approve && s == Waiting { Authorized } else {
    if e == Publish && s == Authorized { Live } else {
      if e == Disabled { Broken } else { s }
    }
  }
}
`

func reachCommand(t *testing.T, dir string, want verify.Verdict, code int, flags ...string) (verification.ReachReport, string) {
	t.Helper()
	args := append([]string{"explore", "model.gt", "--reach", "Publication"}, flags...)
	out, diag, got := toolsCommand(t, dir, "", args...)
	var r verification.ReachReport
	if err := contract.DecodeStrict([]byte(out), &r); err != nil || got != code || r.Traversal != want ||
		r.Scope != "Publication" || !contract.ValidSHA256(r.Subject) || len(r.Sites) != 6 {
		t.Fatalf("%v: expected %s/%d; got %d (%v): %s %s", args, want, code, got, err, diag, out)
	}
	return r, out
}

func TestReachCompiledPublication(t *testing.T) {
	dir := toolsModule(t)
	file := toolsWrite(t, filepath.Join(dir, "model.gt"), reachPublicationModel)
	good, text := reachCommand(t, dir, verify.Exhaustive, 0, "--emit-evidence", "review")
	publish := good.Sites["occurs Publish"]
	if !good.Success() || good.States != 3 || good.Edges != 6 || good.Taken != 2 ||
		good.Sites["reachable published"].Status != reach.Reached || good.Sites["always published approved"].Status != reach.Satisfied ||
		good.Sites["alwaysOrUnreachable unsafe safe"].Status != reach.Optional || good.Sites["sometimes approved published"].Checks != 2 ||
		publish.Status != reach.Reached || publish.Hits != 1 || publish.Checks != 3 || publish.Witness == nil ||
		!slices.Equal(publish.Witness.Events, []string{"Approve", "Publish"}) {
		t.Fatal(text)
	}
	saved := filepath.Join(dir, "review", "evidence.json")
	if data, err := os.ReadFile(saved); err != nil || string(data) != text {
		t.Fatalf("inconsistent published report: %v %s", err, data)
	}
	toolsWrite(t, file, strings.Replace(reachPublicationModel, "{ Live }", "{ s }", 1))
	deny, out := reachCommand(t, dir, verify.Exhaustive, 1)
	if deny.Success() || deny.States != 2 || deny.Edges != 4 || deny.Taken != 1 || deny.Subject == good.Subject ||
		deny.Sites["unreachable unsafe"].Status != reach.Satisfied || deny.Sites["always published approved"].Status != reach.Vacuous ||
		deny.Sites["alwaysOrUnreachable unsafe safe"].Status != reach.Optional {
		t.Fatal(out)
	}
	for _, key := range []string{"reachable published", "sometimes approved published", "occurs Publish"} {
		if v := deny.Sites[key]; v.Status != reach.Violated || v.Witness != nil || v.Hits != 0 {
			t.Fatalf("%s: denial earned credit or fabricated a path: %s", key, out)
		}
	}
	toolsWrite(t, file, strings.Replace(reachPublicationModel, "if e == Disabled", "if e == Disabled || (e == Publish && s == Waiting)", 1))
	bad, out := reachCommand(t, dir, verify.Exhaustive, 1, "--emit-evidence", "unsafe")
	guard := bad.Sites["always published approved"]
	if bad.Success() || bad.States != 4 || bad.Sites["unreachable unsafe"].Status != reach.Violated ||
		bad.Sites["alwaysOrUnreachable unsafe safe"].Status != reach.Violated || guard.Status != reach.Violated ||
		guard.Hits != 1 || guard.Checks != 2 || guard.Witness == nil || guard.Witness.Hit || !slices.Equal(guard.Witness.Events, []string{"Publish"}) {
		t.Fatal(out)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "unsafe", "evidence.json")); err != nil || string(data) != out {
		t.Fatalf("missing closed failure evidence: %v %s", err, data)
	}
	if stdout, _, code := toolsCommand(t, dir, "", "explore", "model.gt", "--reach", "Publication", "--emit-evidence", "review"); code == 0 || stdout != "" {
		t.Fatalf("accepted an existing output: %s", stdout)
	}
	if data, err := os.ReadFile(saved); err != nil || string(data) != text {
		t.Fatalf("overwrote the first review: %v %s", err, data)
	}
}

func TestReachExhaustion(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), reachPublicationModel)
	for _, flags := range [][]string{{"--states", "1"}, {"--depth", "0"}, {"--timeout", "1ns"}} {
		r, text := reachCommand(t, dir, verify.Bounded, 1, append(flags, "--emit-evidence", "partial")...)
		if r.Reason == "" || r.Success() || r.Sites["unreachable unsafe"].Status != reach.Bounded ||
			r.Sites["alwaysOrUnreachable unsafe safe"].Status != reach.Bounded || r.Sites["occurs Publish"].Status != reach.Bounded {
			t.Fatal(text)
		}
		if _, err := os.Stat(filepath.Join(dir, "partial")); !os.IsNotExist(err) {
			t.Fatalf("published incomplete review: %v", err)
		}
	}
}

func TestReachInvalidPlansAndFlags(t *testing.T) {
	dir := toolsModule(t)
	file := toolsWrite(t, filepath.Join(dir, "model.gt"), reachPublicationModel)
	invalid := func(want string, flags ...string) {
		t.Helper()
		args := append([]string{"explore", "model.gt", "--reach", "Publication"}, flags...)
		out, diag, code := toolsCommand(t, dir, "", args...)
		if code == 0 || out != "" || !strings.Contains(diag, want) {
			t.Fatalf("%v: expected %q, got %d: %s %s", args, want, code, diag, out)
		}
	}
	for _, flags := range [][]string{{"--invariant", "safe"}, {"--progress", "Delivery"}, {"--replay", "old.json"}, {"--edges", "1"}, {"--suggest-fairness=false"}} {
		invalid("cannot be combined with --reach", flags...)
	}
	invalid("--emit-evidence", "--emit-evidence=")
	invalid("positive states", "--states", "0")
	for _, tc := range []struct{ old, replacement, want string }{
		{"reach Publication", "reach Other", "requested reach"},
		{"occurs Publish", "occurs Missing", "unknown event"},
		{"occurs Publish", "reachable published", "duplicate reach site"},
		{"always published approved", "always published", "WHEN CHECK"},
		{"always published approved", "always published step", "wrong signature"},
		{"taken credited", "taken approved", "wrong signature"},
		{"reachable published", "reachable missing", "expected public monomorphic function"},
		{"reachable published", "reach Publication", "duplicate //go4t:reach"},
	} {
		toolsWrite(t, file, strings.Replace(reachPublicationModel, tc.old, tc.replacement, 1))
		invalid(tc.want)
	}
}
