package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/reach"
)

func vacuityCommand(t *testing.T, dir string, code int, flags ...string) (verification.VacuityReport, string) {
	t.Helper()
	args := append([]string{"explore", "model.gt", "--reach", "Publication", "--analyze-vacuity"}, flags...)
	out, diag, got := toolsCommand(t, dir, "", args...)
	var r verification.VacuityReport
	if err := contract.DecodeStrict([]byte(out), &r); err != nil || got != code || !contract.ValidSHA256(r.Subject) || r.Reach.Scope != "Publication" {
		t.Fatalf("%v: expected exit %d; got %d (%v): %s %s", args, code, got, err, diag, out)
	}
	return r, out
}

func TestVacuityCompiledPublication(t *testing.T) {
	dir := toolsModule(t)
	model, err := os.ReadFile(filepath.Join("..", "..", "examples", "adequacy", "publication", "model.gt"))
	if err != nil {
		t.Fatal(err)
	}
	toolsWrite(t, filepath.Join(dir, "model.gt"), string(model))
	r, text := vacuityCommand(t, dir, 0, "--sensitivity", "--emit-evidence", "review")
	if !r.Success() || r.Invariant != "safe" || r.Domain.Class != reach.DomainValid || r.Domain.Checked != 3 || r.Domain.Hits != 3 ||
		r.Safety.Status != reach.Satisfied || r.Reach.States != 3 || r.Reach.Edges != 6 || r.Reach.Taken != 6 ||
		r.Reach.Sites["always published approved"].Checks != 1 || r.Reach.Sites["occurs Publish"].Hits != 3 {
		t.Fatal(text)
	}
	s := r.Sensitivity
	if s == nil || s.Edits != 12 || s.ReachedDifference != 12 || s.ChangedReachSet != 4 || s.SafeSatisfied != 12 || s.SafeViolated != 0 ||
		s.Sites["always published approved"] != (reach.SiteSensitivity{Active: 9, Hit: 9, Vacuous: 3}) || s.Sites["occurs Publish"].Hit != 12 {
		t.Fatalf("wrong publication sensitivity: %s", text)
	}
	if saved, err := os.ReadFile(filepath.Join(dir, "review", "evidence.json")); err != nil || string(saved) != text {
		t.Fatalf("inconsistent review: %v %s", err, saved)
	}
	if out, _, code := toolsCommand(t, dir, "", "explore", "model.gt", "--reach", "Publication", "--analyze-vacuity", "--emit-evidence", "review"); code == 0 || out != "" {
		t.Fatalf("reused review destination: %s", out)
	}
	plain, text := vacuityCommand(t, dir, 0)
	if plain.Sensitivity != nil || plain.Subject == r.Subject || plain.Domain != r.Domain {
		t.Fatalf("sensitivity mode not isolated: %s", text)
	}
}

const vacuityRecord = `package record
//go4t:reach Publication
//go4t:reachable ready
//go4t:occurs Tick

type Stage = Draft | Edited | Finished deriving Eq
type State = State{ok: Bool, stage: Stage}
type Event = Tick
func initial() State { State(true, Draft) }
func step(s State, e Event) State { s }
func ready(s State) Bool { s.ok }
func safe(s State) Bool { s.ok || s.stage == Finished }
func impossible(s State) Bool { s.ok && !s.ok }
`

func TestVacuityCompiledRecord(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), vacuityRecord)
	r, out := vacuityCommand(t, dir, 0, "--states", "1")
	if !r.Success() || r.StateLimit != 1 || r.Reach.States != 1 || r.Domain.Class != reach.Nontrivial || r.Domain.Checked != 6 || r.Domain.Hits != 4 {
		t.Fatalf("used reachable states instead of Bool × Stage: %s", out)
	}
	bad, out := vacuityCommand(t, dir, 1, "--states", "1", "--invariant", "impossible", "--emit-evidence", "refutation")
	if bad.Success() || !bad.Reach.Success() || bad.Subject == r.Subject || bad.Domain.Class != reach.DomainUnsat || bad.Domain.Checked != 6 ||
		bad.Domain.Hits != 0 || bad.Safety.Status != reach.Violated || bad.Safety.Witness == nil || bad.Safety.Witness.Events == nil || len(bad.Safety.Witness.Events) != 0 {
		t.Fatalf("lost reach/safety distinction: %s", out)
	}
	if saved, err := os.ReadFile(filepath.Join(dir, "refutation", "evidence.json")); err != nil || string(saved) != out {
		t.Fatalf("closed violation not published: %v %s", err, saved)
	}
}

func TestVacuityOversizedProduct(t *testing.T) {
	// The product does not even fit in uint64. The graph still has one
	// reachable state, which is not enough to classify the type.
	dir := toolsModule(t)
	var fields strings.Builder
	for i := range 64 {
		fmt.Fprintf(&fields, ", flag%d: Bool", i)
	}
	src := strings.NewReplacer("stage: Stage", "stage: Stage"+fields.String(),
		"State(true, Draft)", "State(true, Draft"+strings.Repeat(", false", 64)+")").Replace(vacuityRecord)
	toolsWrite(t, filepath.Join(dir, "model.gt"), src)
	r, out := vacuityCommand(t, dir, 1, "--sensitivity", "--emit-evidence", "partial")
	if !r.Reach.Success() || r.Traversal != verify.Bounded || r.Domain.Class != "" || r.Domain.Checked != 0 ||
		r.Sensitivity == nil || r.Sensitivity.Edits != 0 {
		t.Fatalf("classified truncated domain: %s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "partial")); !os.IsNotExist(err) {
		t.Fatalf("published incomplete domain: %v", err)
	}
}

func TestVacuitySelectorsAndBounds(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), reachPublicationModel+`
//go4t:history Approval
//go4t:memory initialHistory updateHistory validTransition
//go4t:known historyKnown
//go4t:fact granted 1
type History = Absent | Granted deriving Eq
func initialHistory() History { Absent }
func updateHistory(h History, s State, e Event, after State) History { h }
func validTransition(h History, s State, e Event, after State) Bool { true }
func historyKnown(h History) Bool { true }
func granted(h History, s State) Bool { h == Granted }
`)
	r, out := vacuityCommand(t, dir, 0, "--sensitivity")
	// Disabled is disallowed, not a third mutation column. Broken is an
	// unreachable source, but still in the full domain and the table.
	if r.Domain.Class != reach.Nontrivial || r.Domain.Hits != 3 || r.Domain.Checked != 4 || r.Reach.Taken != 2 || r.Reach.Edges != 6 ||
		r.Sensitivity == nil || r.Sensitivity.Edits != 24 || r.Sensitivity.ReachedDifference != 18 || r.Sensitivity.SafeViolated != 6 {
		t.Fatal(out)
	}
	for _, flags := range [][]string{{"--states", "1"}, {"--timeout", "1ns"}} {
		r, out = vacuityCommand(t, dir, 1, append(flags, "--sensitivity", "--emit-evidence", "partial")...)
		if r.Traversal != verify.Bounded || r.Reason == "" || r.Success() || r.Sensitivity == nil || r.Sensitivity.Edits != 0 {
			t.Fatal(out)
		}
		if _, err := os.Stat(filepath.Join(dir, "partial")); !os.IsNotExist(err) {
			t.Fatalf("published incomplete review: %v", err)
		}
	}
}

func TestVacuityInvalidProfiles(t *testing.T) {
	dir := toolsModule(t)
	file := toolsWrite(t, filepath.Join(dir, "model.gt"), vacuityRecord)
	invalid := func(want string, flags ...string) {
		t.Helper()
		args := append([]string{"explore", "model.gt", "--reach", "Publication", "--analyze-vacuity"}, flags...)
		out, diag, code := toolsCommand(t, dir, "", args...)
		if code == 0 || out != "" || !strings.Contains(diag, want) {
			t.Fatalf("%v: expected %q, got %d: %s %s", args, want, code, diag, out)
		}
	}
	invalid("wrong signature", "--invariant", "step")
	invalid("public monomorphic function", "--invariant", "absent")
	invalid("positive states", "--states", "0")
	invalid("--emit-evidence", "--emit-evidence=")
	invalid("cannot be combined with --reach", "--progress", "Delivery")
	invalid("cannot be combined with --reach", "--replay", "previous.json")
	for _, tc := range []struct{ field, value, want string }{
		{"Int", "0", "finite comparable State"},
		{"Flags", "Flags(true)", "flat Bool/enum record"},
	} {
		src := strings.NewReplacer("stage: Stage", "stage: Stage, extra: "+tc.field, "State(true, Draft)", "State(true, Draft, "+tc.value+")").Replace(vacuityRecord)
		toolsWrite(t, file, src+"\ntype Flags = Flags{bit: Bool}\n")
		invalid(tc.want)
	}
}
