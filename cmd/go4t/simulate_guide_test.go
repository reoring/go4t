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
)

const guidedScheduleModel = `package timer
//go4t:scenario Race
//go4t:at 1 deadline Expire fault
//go4t:at 1 reply Reply
//go4t:scenario Bug noExpiry
//go4t:at 1 deadline Expire fault
//go4t:at 1 reply Reply
//go4t:guide Timing
//go4t:target expired
//go4t:target waiting
//go4t:maximize pressure
//go4t:minimize pressure

type State = Waiting | Late | Responded | Closed deriving Eq
type Event = Reply | Expire
func initial() State { Waiting }
func step(s State, e Event) State {
  match (s, e) {
    (Waiting, Reply) => Responded
    (Waiting, Expire) => Late
    _ => Closed
  }
}
func safe(s State) Bool { true }
func noExpiry(s State) Bool { s != Late }
func expired(s State) Bool { s == Late }
func waiting(s State) Bool { s == Waiting }
func pressure(s State) Int {
  match s {
    Late => 19
    Responded => -7
    _ => 1
  }
}
`

func guidedScheduleCLI(t *testing.T, dir string, want verify.Verdict, flags ...string) verification.GuidedSimulationReport {
	t.Helper()
	out, diag, code := toolsCommand(t, dir, "", append([]string{"simulate", "model.gt", "--guide", "Timing"}, flags...)...)
	var g verification.GuidedSimulationReport
	if err := contract.DecodeStrict([]byte(out), &g); err != nil || g.Verdict != want || (code == 0) != (want == verify.Tested) {
		t.Fatalf("simulate %v: want %s, got exit %d (%v): %s %s", flags, want, code, err, out, diag)
	}
	return g
}

func TestSimulateGuideIntermediateStateEvidence(t *testing.T) {
	dir := toolsModule(t)
	model := toolsWrite(t, filepath.Join(dir, "model.gt"), guidedScheduleModel)
	// Start with a reply. Splitting the only tie then enters Late before
	// both schedules finish in Closed, with disjoint extrema.
	var seed uint64
	for ; seed < 64; seed++ {
		pick, err := decision.Generate(seed, nil).Choose("ready", []string{"deadline", "reply"})
		if err != nil {
			t.Fatal(err)
		}
		if pick == 1 {
			break
		}
	}
	if seed == 64 {
		t.Fatal("no reply-first seed")
	}
	for _, tc := range []struct {
		scenario, trials string
		verdict          verify.Verdict
		observed         int
	}{
		{"Race", "2", verify.Tested, 3},
		{"Bug", "9", verify.Counterexample, 2},
	} {
		g := guidedScheduleCLI(t, dir, tc.verdict, "--scenario", tc.scenario, "--trials", tc.trials, "--seed", strconv.FormatUint(seed, 10), "--emit-evidence", tc.scenario)
		s := g.Stats
		if g.Seed != seed || g.Guide != "Timing" || s.Confirmed != 2 || s.Fresh != 1 || s.Branched != 1 || s.SelectedTrial != 2 ||
			s.Hits["expired"] != 1 || s.Hits["waiting"] != 2 || s.Max["pressure"] != 19 || s.Min["pressure"] != -7 {
			t.Fatalf("missing intermediate observations: %+v", g)
		}
		f := g.SelectedFeedback
		if f == nil || !slices.Contains(f.Sites, "expired") || f.Max["pressure"] != 19 || f.Min["pressure"] != 1 {
			t.Fatalf("attributed another schedule's minimum to the selected run: %+v", f)
		}
		r := g.Selected
		if r == nil || r.Seed != seed+1 || r.Verdict != tc.verdict || len(r.Observations) != tc.observed || len(r.Choices) != tc.observed-1 ||
			r.Observations[1].ID != "deadline" || !r.Observations[1].Fault || r.Observations[1].Safe != (tc.verdict == verify.Tested) {
			t.Fatalf("selected wrong schedule: %+v", r)
		}
		data, err := abstractJSON(r)
		if err != nil {
			t.Fatal(err)
		}
		_, replay := simulateCLI(t, dir, tc.verdict, "--replay", tc.scenario)
		if replay != string(data) {
			t.Fatalf("replay did not reproduce selected run: %s vs %s", replay, data)
		}
	}
	// Even a guide-only source change invalidates the original model pin.
	toolsWrite(t, model, strings.Replace(guidedScheduleModel, "Late => 19", "Late => 21", 1))
	rejectSimulation(t, dir, "REPLAY_DRIFT", "--replay", "Race")
}

func TestSimulateGuideCutoff(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), guidedScheduleModel)
	g := guidedScheduleCLI(t, dir, verify.Bounded, "--scenario", "Race", "--trials", "3", "--steps", "1", "--emit-evidence", "partial")
	if !strings.Contains(g.Reason, "steps exceed") || g.Stats.Confirmed != 0 || g.Stats.Hits["waiting"] != 0 || len(g.Stats.Max) != 0 || g.Selected != nil || g.SelectedFeedback != nil {
		t.Fatalf("credited an incomplete schedule: %+v", g)
	}
	if _, err := os.Stat(filepath.Join(dir, "partial")); !os.IsNotExist(err) {
		t.Fatal("published partial evidence", err)
	}
}

func TestSimulateGuideRejectsInvalidPlan(t *testing.T) {
	dir := toolsModule(t)
	model := toolsWrite(t, filepath.Join(dir, "model.gt"), guidedScheduleModel)
	for _, flags := range [][]string{
		{"--guide", "Timing"}, {"--trials", "2"}, {"--trials", "0"},
		{"--guide", "Timing", "--trials", "0"}, {"--guide", "Timing", "--trials", "100001"},
	} {
		rejectSimulation(t, dir, "--trials", append([]string{"--scenario", "Race"}, flags...)...)
	}
	rejectSimulation(t, dir, "alone", "--guide", "Timing", "--trials", "2", "--replay", "old")
	rejectSimulation(t, dir, "missing //go4t:guide", "--guide", "Missing", "--trials", "2", "--scenario", "Race")
	for _, tc := range []struct{ directive, reason string }{
		{"target pressure", "expected pressure(State) Bool"},
		{"maximize expired", "expected expired(State) Int"},
		{"target step", "expected step(State) Bool"},
		{"target expired()", "target NAME"},
		{"target waiting", "duplicate"},
	} {
		toolsWrite(t, model, strings.Replace(guidedScheduleModel, "target expired", tc.directive, 1))
		rejectSimulation(t, dir, tc.reason, "--scenario", "Race", "--guide", "Timing", "--trials", "2")
	}
}
