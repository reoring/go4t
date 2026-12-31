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

const historyPublication = `package publication
//go4t:scenario Race safe
//go4t:at 1 approve Approve
//go4t:at 1 publish Publish
//go4t:guide Approval
//go4t:target published
//go4t:reach Publication
//go4t:always published approved
//go4t:history PriorApproval
//go4t:memory initialHistory updateHistory validTransition
//go4t:known historyKnown
//go4t:fact requested 1
//go4t:fact receipt 3

type State = Waiting | Authorized | Live deriving Eq
type Event = Approve | Publish deriving Eq
type History = Absent | Requested | Granted | Missing deriving Eq
func initial() State { Waiting }
func step(s State, e Event) State {
  if e == Approve && s == Waiting { Authorized } else {
    if e == Publish && s == Authorized { Live } else { s }
  }
}
func published(s State) Bool { s == Live }
func approved(s State) Bool { s != Waiting }
func safe(s State) Bool { !published(s) || approved(s) }
func initialHistory() History { Absent }
func historyKnown(h History) Bool { h != Missing }
func validTransition(h History, s State, e Event, next State) Bool {
  s == Live || next != Live || h == Granted
}
func updateHistory(h History, s State, e Event, next State) History {
  if e == Approve && s == Waiting && next == Authorized { Granted } else {
    if e == Approve && h == Absent { Requested } else { h }
  }
}
func requested(h History, s State) Bool { h != Absent }
func receipt(h History, s State) Bool { h == Granted }
`

func historyBypass() string {
	return strings.Replace(historyPublication, "e == Publish && s == Authorized", "e == Publish", 1)
}

func historyCommand(t *testing.T, dir string, status reach.Status, flags ...string) (verification.HistoryReport, string) {
	t.Helper()
	args := append([]string{"explore", "model.gt", "--history", "PriorApproval"}, flags...)
	out, diag, code := toolsCommand(t, dir, "", args...)
	var r verification.HistoryReport
	want := 1
	if status == reach.Satisfied {
		want = 0
	}
	if err := contract.DecodeStrict([]byte(out), &r); err != nil || r.Scope != "PriorApproval" || !contract.ValidSHA256(r.Subject) ||
		r.Status != status || r.Success() != (want == 0) || code != want {
		t.Fatalf("%v: expected %s/%d, got %d (%v): %s %s", args, status, want, code, err, out, diag)
	}
	return r, out
}

func TestHistoryCompiledPublication(t *testing.T) {
	dir := toolsModule(t)
	file := toolsWrite(t, filepath.Join(dir, "model.gt"), historyPublication)
	good, out := historyCommand(t, dir, reach.Satisfied, "--emit-evidence", "normal")
	if good.Traversal != verify.Exhaustive || good.States != 3 || good.Edges != 6 || good.Projection != "SUFFICIENT" ||
		len(good.Pairs) != 0 || good.Witness != nil || good.UnknownStates != 0 || good.Refinement != nil {
		t.Fatal(out)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "normal", "evidence.json")); err != nil || string(data) != out {
		t.Fatalf("inconsistent closed review: %v %s", err, data)
	}
	toolsWrite(t, file, historyBypass())
	bad, out := historyCommand(t, dir, reach.Violated, "--emit-evidence", "bypass")
	if bad.Traversal != verify.Exhaustive || bad.Subject == good.Subject || bad.States != 5 || bad.Edges != 10 || bad.Taken != 10 ||
		bad.Witness == nil || !slices.Equal(bad.Witness.Events, []string{"Publish"}) || bad.Projection != "INSUFFICIENT" ||
		bad.PairsBounded || len(bad.Pairs) != 2 || bad.Refinement == nil || !bad.Refinement.Complete || bad.Refinement.Bounded ||
		bad.Refinement.Cost != 3 || !slices.Equal(bad.Refinement.Fields, []string{"receipt"}) {
		t.Fatal(out)
	}
	// A request separates the first pair but fails after an ineffective
	// post-publication Approve. The receipt separates the closed product.
	for i, right := range [][]string{{"Publish"}, {"Publish", "Approve"}} {
		pair := bad.Pairs[i]
		if !slices.Equal(pair.Left, []string{"Approve", "Publish"}) || !slices.Equal(pair.Right, right) {
			t.Fatalf("wrong pair %d: %s", i, out)
		}
	}
	if stdout, _, code := toolsCommand(t, dir, "", "explore", "model.gt", "--history", "PriorApproval", "--emit-evidence", "bypass"); code == 0 || stdout != "" {
		t.Fatalf("accepted an existing review: %s", stdout)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "bypass", "evidence.json")); err != nil || string(data) != out {
		t.Fatalf("missing or changed bypass evidence: %v %s", err, data)
	}
}

func TestHistoryCompiledBoundsAndUnknown(t *testing.T) {
	dir := toolsModule(t)
	file := toolsWrite(t, filepath.Join(dir, "model.gt"), historyBypass())
	partial, out := historyCommand(t, dir, reach.Violated, "--depth", "2", "--emit-evidence", "partial")
	if partial.Traversal != verify.Bounded || partial.Reason == "" || partial.Witness == nil || len(partial.Pairs) != 2 ||
		partial.Projection != "INSUFFICIENT" || partial.Refinement != nil {
		t.Fatal(out)
	}
	toolsWrite(t, file, strings.Replace(historyBypass(), "initialHistory() History { Absent }", "initialHistory() History { Missing }", 1))
	unknown, out := historyCommand(t, dir, reach.Unknown, "--emit-evidence", "partial")
	if unknown.Traversal != verify.Exhaustive || unknown.UnknownStates == 0 || unknown.UnknownWitness == nil ||
		unknown.UnknownWitness.Events == nil || len(unknown.UnknownWitness.Events) != 0 || unknown.Witness != nil ||
		unknown.Projection != "UNKNOWN" || unknown.Refinement != nil || len(unknown.Pairs) != 0 {
		t.Fatal(out)
	}
	if _, err := os.Stat(filepath.Join(dir, "partial")); !os.IsNotExist(err) {
		t.Fatalf("published a partial or unknown review: %v", err)
	}
}

func TestHistoryCompiledRecordAndSelectors(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), `package publication
//go4t:history PriorApproval
//go4t:memory reset remember valid
//go4t:allowed legal
//go4t:taken changed
//go4t:enabled enabled

type State = Waiting | Live deriving Eq
type Event = Approve | Publish | Hidden deriving Eq
type History = { granted: Bool }
func initial() State { Waiting }
func step(s State, e Event) State { if e == Approve { s } else { Live } }
func legal(s State, e Event) Bool { e != Hidden }
func changed(s State, e Event, next State) Bool { s != next }
func enabled(s State, e Event) Bool { s == Waiting && e == Publish }
func reset() History { History(false) }
func remember(h History, s State, e Event, next State) History {
  History(h.granted || (e == Approve && s == Waiting))
}
func valid(h History, s State, e Event, next State) Bool {
  s == Live || next != Live || h.granted
}
`)
	r, out := historyCommand(t, dir, reach.Violated)
	if r.Traversal != verify.Exhaustive || r.States != 4 || r.Edges != 8 || r.Taken != 2 || r.Witness == nil ||
		!slices.Equal(r.Witness.Events, []string{"Publish"}) || len(r.Pairs) != 1 || !slices.Equal(r.Pairs[0].Left, []string{"Approve", "Publish"}) {
		t.Fatal(out)
	}
}

func TestHistoryInvalidPlansAndFlags(t *testing.T) {
	dir := toolsModule(t)
	file := toolsWrite(t, filepath.Join(dir, "model.gt"), historyPublication)
	invalid := func(want string, flags ...string) {
		t.Helper()
		args := append([]string{"explore", "model.gt", "--history", "PriorApproval"}, flags...)
		out, diag, code := toolsCommand(t, dir, "", args...)
		if code == 0 || out != "" || !strings.Contains(diag, want) {
			t.Fatalf("%v: expected %q, got %d: %s %s", args, want, code, out, diag)
		}
	}
	for _, flags := range [][]string{{"--invariant", "safe"}, {"--replay", "old.json"}, {"--progress", "Delivery"}, {"--edges", "1"}} {
		invalid("cannot be combined with --history", flags...)
	}
	invalid("--emit-evidence", "--emit-evidence=")
	invalid("positive states", "--states", "0")
	for _, tc := range []struct{ before, after, want string }{
		{"history PriorApproval", "history Other", "requested history"},
		{"memory initialHistory updateHistory validTransition", "memory initialHistory validTransition updateHistory", "wrong signature"},
		{"memory initialHistory updateHistory validTransition", "memory initialHistory updateHistory", "INITIAL UPDATE VALID"},
		{"known historyKnown", "known published", "wrong signature"},
		{"fact receipt 3", "fact requested 2", "duplicate history fact"},
		{"fact receipt 3", "fact receipt 0", "positive history fact cost"},
		{"fact receipt 3", "fact receipt -1", "positive history fact cost"},
		{"fact receipt 3", "fact published 1", "wrong signature"},
		{"fact receipt 3", "fact receipt;panic() 1", "expected public monomorphic function"},
		{"func receipt(h History, s State) Bool { h == Granted }", "func receipt(h History, s State) Bool { receipt(h, s) }", "recursive"},
		{"type History = Absent | Requested | Granted | Missing", "type History = Absent | Requested | Granted | Missing | Other(Int)", "finite comparable History"},
	} {
		toolsWrite(t, file, strings.Replace(historyPublication, tc.before, tc.after, 1))
		invalid(tc.want)
	}
}
