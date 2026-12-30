package main

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/simulation"
)

const deadlineModel = `package deadlines
//go4t:scenario Race
//go4t:at 1125899906842624 reply Reply
//go4t:at 1125899906842624 deadline Expire fault
//go4t:scenario Early safe
//go4t:at 7 reply Reply
//go4t:scenario Busy
//go4t:at 0 first Reply fault
//go4t:at 0 retry Reply fault
//go4t:at 7 timer Expire
//go4t:scenario Initial settled
//go4t:at 0 reply Reply

type State = Waiting | Completed | Expired deriving Eq
type Event = Reply | Expire
func initial() State { Waiting }
func step(s State, e Event) State {
  match (s, e) {
    (Waiting, Reply) => Completed
    (Waiting, Expire) => Expired
    _ => s
  }
}
func safe(s State) Bool { s != Expired }
func settled(s State) Bool { s != Waiting }
`

func simulateCLI(t *testing.T, dir string, want verify.Verdict, flags ...string) (verification.SimulationReport, string) {
	t.Helper()
	out, diag, code := toolsCommand(t, dir, "", append([]string{"simulate", "model.gt"}, flags...)...)
	var r verification.SimulationReport
	if err := contract.DecodeStrict([]byte(out), &r); err != nil || r.Verdict != want || (code == 0) != (want == verify.Tested) {
		t.Fatalf("simulate %v: want %s, got exit %d (%v): %s %s", flags, want, code, err, out, diag)
	}
	if !contract.ValidSHA256(r.Subject) || !contract.ValidSHA256(r.Protocol) || r.Choices == nil || r.Observations == nil {
		t.Fatalf("incomplete simulation: %s", out)
	}
	return r, out
}

func rejectSimulation(t *testing.T, dir, reason string, flags ...string) {
	t.Helper()
	out, diag, code := toolsCommand(t, dir, "", append([]string{"simulate", "model.gt"}, flags...)...)
	if code == 0 || out != "" || !strings.Contains(diag, reason) {
		t.Fatalf("simulate %v: expected %q, got exit %d: %s %s", flags, reason, code, out, diag)
	}
}

func TestSimulateDeadlineTie(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), deadlineModel)
	ready := []string{"deadline", "reply"}
	// Select both winners without pinning this test to particular RNG bits.
	for winner, verdict := range []verify.Verdict{verify.Counterexample, verify.Tested} {
		var seed uint64
		for ; seed < 64; seed++ {
			tape := decision.Generate(seed, nil)
			pick, err := tape.Choose("ready", ready)
			if err != nil || tape.Finish() != nil {
				t.Fatal(err)
			}
			if pick == winner {
				break
			}
		}
		if seed == 64 {
			t.Fatal("no seed for", ready[winner])
		}
		name := ready[winner]
		r, out := simulateCLI(t, dir, verdict, "--scenario", "Race", "--seed", strconv.FormatUint(seed, 10), "--steps", "2", "--emit-evidence", name)
		if len(r.Choices) != winner+1 || !slices.Equal(r.Choices[0].Options, ready) || len(r.Observations) != winner+2 {
			t.Fatal(out)
		}
		first := r.Observations[1]
		if first.At != 1<<50 || first.ID != name || first.Fault != (winner == 0) || first.Safe != (winner == 1) || first.State == r.Observations[0].State {
			t.Fatal(out)
		}
		if winner == 1 && (r.Observations[2].State != first.State || !r.Observations[2].Fault || r.Observations[2].At != first.At) {
			t.Fatal("the deadline must not supersede a completed response", out)
		}
		_, replayed := simulateCLI(t, dir, verdict, "--replay", name)
		if replayed != out {
			t.Fatalf("replay changed: %s vs %s", replayed, out)
		}
	}
}

func TestSimulateBounds(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), deadlineModel)
	for _, tc := range []struct {
		flags    []string
		reason   string
		observed int
	}{
		{[]string{"--time-mode", "bounded", "--quantum", "1", "--steps", "2"}, "steps exceed", 3},
		{[]string{"--max-faults", "1"}, "faults exceed", 2},
		{[]string{"--max-time", "6"}, "time exceeds", 3},
		{[]string{"--max-pending", "2"}, "pending actions", 1},
		{[]string{"--timeout", "1ns"}, "execution timeout", 0},
	} {
		r, out := simulateCLI(t, dir, verify.Bounded, append([]string{"--scenario", "Busy", "--emit-evidence", "partial"}, tc.flags...)...)
		if !strings.Contains(r.Reason, tc.reason) || len(r.Observations) != tc.observed {
			t.Fatal(out)
		}
		if r.Policy.TimeMode == simulation.Bounded && (r.Observations[1].At != 0 || r.Observations[2].At != 7) {
			t.Fatal("clock did not advance after one ready step", out)
		}
		if _, err := os.Stat(filepath.Join(dir, "partial")); !os.IsNotExist(err) {
			t.Fatal("published a cutoff", err)
		}
	}
}

func TestSimulateStrictReplay(t *testing.T) {
	dir := toolsModule(t)
	model := toolsWrite(t, filepath.Join(dir, "model.gt"), deadlineModel)
	r, out := simulateCLI(t, dir, verify.Tested, "--scenario", "Early", "--time-mode", "explicit", "--emit-evidence", "run")
	if len(r.Choices) != 2 || !slices.Equal(r.Choices[0].Options, []string{simulation.Advance}) || r.Observations[1].At != 7 {
		t.Fatal(out)
	}
	path := filepath.Join(dir, "run", "evidence.json")
	if b, err := os.ReadFile(path); err != nil || string(b) != out {
		t.Fatal("published evidence differs", err)
	}
	rejectSimulation(t, dir, "refusing to replace", "--scenario", "Early", "--emit-evidence", "run")
	rejectSimulation(t, dir, "alone", "--replay", "run", "--seed", "1")
	toolsWrite(t, model, strings.Replace(deadlineModel, "s != Expired", "s == Expired", 1))
	rejectSimulation(t, dir, "REPLAY_DRIFT", "--replay", "run")
	toolsWrite(t, model, deadlineModel)
	for _, tc := range []struct {
		change func(*verification.SimulationReport)
		reason string
	}{
		{func(x *verification.SimulationReport) { x.Seed++ }, "REPLAY_DRIFT"},
		{func(x *verification.SimulationReport) { x.Policy.MaxSteps++ }, "REPLAY_DRIFT"},
		{func(x *verification.SimulationReport) { x.Tool += "other" }, "REPLAY_DRIFT"},
		{func(x *verification.SimulationReport) { x.Choices[1].Options[0] = "other" }, "REPLAY_DRIFT"},
		{func(x *verification.SimulationReport) { x.Observations[1].At++ }, "NONDETERMINISTIC_EXECUTION"},
		{func(x *verification.SimulationReport) { x.Observations[1].State = x.Observations[0].State }, "NONDETERMINISTIC_EXECUTION"},
	} {
		var changed verification.SimulationReport
		if err := contract.DecodeStrict([]byte(out), &changed); err != nil {
			t.Fatal(err)
		}
		tc.change(&changed)
		data, err := abstractJSON(changed)
		if err != nil {
			t.Fatal(err)
		}
		toolsWrite(t, path, string(data))
		rejectSimulation(t, dir, tc.reason, "--replay", "run")
	}
	for _, extra := range []string{`"seed":"1",`, `"extra":0,`, `"extra":null,`} {
		toolsWrite(t, path, "{"+extra+out[1:])
		rejectSimulation(t, dir, "invalid simulation evidence", "--replay", "run")
	}
}

func TestSimulateUnsafeInitialRejectsUnusedTape(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), deadlineModel)
	r, out := simulateCLI(t, dir, verify.Counterexample, "--scenario", "Initial", "--emit-evidence", "run")
	if len(r.Choices) != 0 || len(r.Observations) != 1 || r.Observations[0].Safe || r.Invariant != "settled" {
		t.Fatal(out)
	}
	simulateCLI(t, dir, verify.Counterexample, "--replay", "run")
	r.Choices = []decision.Choice{{Site: "ready", Kind: "choice", Options: []string{"reply"}}}
	data, err := abstractJSON(r)
	if err != nil {
		t.Fatal(err)
	}
	toolsWrite(t, filepath.Join(dir, "run", "evidence.json"), string(data))
	rejectSimulation(t, dir, "unconsumed", "--replay", "run")
}

func TestSimulateRejectsInvalidSchedule(t *testing.T) {
	dir := toolsModule(t)
	path := toolsWrite(t, filepath.Join(dir, "model.gt"), deadlineModel)
	rejectSimulation(t, dir, "positive", "--scenario", "Race", "--steps", "0")
	rejectSimulation(t, dir, "time-mode", "--scenario", "Race", "--time-mode", "wall")
	rejectSimulation(t, dir, "missing //go4t:scenario", "--scenario", "Missing")
	for _, tc := range []struct{ directive, reason string }{
		{"at 1 reply Expire", "duplicate action"},
		{"at -1 bad Reply", "nonnegative"},
		{"at 1 bad Reply maybe", "[fault]"},
		{"at 1 bad Other", "unknown event"},
		{"at 1 bad Reply()", "unknown event"},
		{"allowed permitted", "does not support"},
		{"scenario Race", "duplicate scenario"},
	} {
		toolsWrite(t, path, strings.Replace(deadlineModel, "//go4t:scenario Early", "//go4t:"+tc.directive+"\n//go4t:scenario Early", 1))
		rejectSimulation(t, dir, tc.reason, "--scenario", "Race")
	}
}
