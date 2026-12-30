package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/replay"
	"github.com/reoring/go4t/verify"
	c "github.com/reoring/go4t/verify/conformance"
)

const traceGate = `package gate
//go4t:conformance Publish
//go4t:observe project
//go4t:effects operations
//go4t:reads Observe
//go4t:cost calls
//go4t:allowed allowed

type State = Empty | Live deriving Eq, Debug
type Event = Publish | Poll deriving Eq, Debug
type Effect = Observe | Write deriving Debug
type Observation = {live: Bool, phase: State}
func initial() State { Empty }
func step(s State, e Event) State { if e == Publish { Live } else { s } }
func allowed(s State, e Event) Bool { e == Poll || s == Empty }
func project(s State) Observation { Observation(s == Live, s) }
func operations(s State, e Event, next State) List[Effect] {
  if s == next { [Observe] } else { [Observe, Write] }
}
func calls(s State, e Event, next State) Int { if s == next { 1 } else { 2 } }
`

func traceCLI(t *testing.T, dir, model, name, output string, want verify.Verdict, status int, args ...string) (verification.ConformanceReport, *c.Suite) {
	t.Helper()
	cmd := []string{"explore", model, "--conformance", name, "--coverage", "transitions", "--emit-traces", output}
	out, diag, exit := toolsCommand(t, dir, "", append(cmd, args...)...)
	var report verification.ConformanceReport
	if err := json.Unmarshal([]byte(out), &report); err != nil || exit != status || report.Verdict != want {
		t.Fatalf("%v %v: want %s/%d; got %d: %v\n%s%s", cmd, args, want, status, exit, err, out, diag)
	}
	path := filepath.Join(dir, output)
	if want != verify.Exhaustive {
		if _, err := os.Stat(path); !os.IsNotExist(err) || report.Counts != nil || report.Digest != "" {
			t.Fatal("incomplete model published as complete")
		}
		return report, nil
	}
	evidence, err := os.ReadFile(filepath.Join(path, "evidence.json"))
	if err != nil || string(evidence) != out {
		t.Fatalf("evidence: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(path, "suite.json"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := replay.DecodeSuite(data, report.Digest)
	if err != nil {
		t.Fatal(err)
	}
	if s.Identity != report.Identity || report.Counts == nil || s.Counts != *report.Counts || !contract.ValidSHA256(report.Identity.Subject) {
		t.Fatal("wrong model identity")
	}
	if _, err := replay.DecodeSuite(data, strings.Repeat("0", 64)); err == nil {
		t.Fatal("wrong trusted digest accepted")
	}
	return report, s
}

func TestConformanceSuite(t *testing.T) {
	dir := toolsModule(t)
	file := toolsWrite(t, filepath.Join(dir, "gate.gt"), traceGate)
	first, s := traceCLI(t, dir, file, "Publish", "first", verify.Exhaustive, 0)
	second, _ := traceCLI(t, dir, file, "Publish", "second", verify.Exhaustive, 0)
	if first.Digest != second.Digest || first.Counts.States != 2 || first.Counts.Transitions != 3 || first.Counts.SelfLoops != 2 {
		t.Fatalf("unstable cover: %+v, %+v", first, second)
	}
	_, obs, err := s.Advance(0, []string{"Publish"})
	if err != nil || obs.State["live"] != "true" || obs.State["phase"] != "Live" || obs.Cost == nil || *obs.Cost != 2 || !slices.Equal(obs.Marks, []c.Mark{{Kind: c.Read, Name: "Observe"}, {Kind: c.Effect, Name: "Write"}}) {
		t.Fatalf("wrong ordered projection: %+v %v", obs, err)
	}
	if _, _, err := s.Advance(0, []string{"Publish", "Publish"}); err == nil {
		t.Fatal("disabled Publish accepted")
	}
	data, err := os.ReadFile(filepath.Join(dir, "first", "suite.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{bytes.Replace(data, []byte(`"true"`), []byte(`"false"`), 1), bytes.Replace(data, []byte(`"Write"`), []byte(`"Observe"`), 1), append([]byte(`{"unknown":0,`), data[1:]...)} {
		if _, err := replay.DecodeSuite(bad, first.Digest); err == nil {
			t.Fatal("altered evidence accepted")
		}
	}
	toolsWrite(t, filepath.Join(dir, "contract.json"), `{"version":1,"target":"Publish","assumptions":[{"id":"delivery","event":"Publish","statement":"delivery is reliable"}]}`)
	gated, _ := traceCLI(t, dir, file, "Publish", "blocked", verify.Exhaustive, 1, "--contract", "contract.json")
	if gated.Contract == nil || gated.Contract.Gate != contract.Blocked || gated.Identity.Contract == "" || gated.Digest == first.Digest {
		t.Fatalf("missing evidence gate: %+v", gated)
	}
	for _, flag := range []string{"--depth", "--edges", "--states", "--steps"} {
		v := "1"
		if flag == "--depth" {
			v = "0"
		}
		traceCLI(t, dir, file, "Publish", flag[2:], verify.Bounded, 1, flag, v)
	}
	toolsWrite(t, file, strings.Replace(traceGate, "Observe | Write", "Observe | Modified", 1))
	if out, _, code := toolsCommand(t, dir, "", "explore", file, "--conformance", "Publish", "--emit-traces", "invalid"); code == 0 || out != "" {
		t.Fatal("invalid model generated a suite")
	}
}

func TestConformanceFinalizer(t *testing.T) {
	dir := toolsModule(t)
	if err := os.Mkdir(filepath.Join(dir, "policy"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"lifecycle.gt", "policy/decision.gt"} {
		data, err := os.ReadFile(filepath.Join("../../controller/finalizer/model", file))
		if err != nil {
			t.Fatal(err)
		}
		toolsWrite(t, filepath.Join(dir, file), string(data))
	}
	_, s := traceCLI(t, dir, "lifecycle.gt", "Cleanup", "review", verify.Exhaustive, 0)
	want := c.Counts{States: 748, Transitions: 11220, SelfLoops: 7174, Traces: 10473, Steps: 121708}
	if s.Counts != want {
		t.Fatalf("model denominator changed: %+v", s.Counts)
	}
	_, obs, err := s.Advance(0, []string{"Observe", "Submit", "Delete", "Observe", "Submit", "DeliverClose", "FinishClose"})
	if err != nil || obs.State["receipt"] != "Closed" || obs.State["owner"] != "Deleting" || obs.State["held"] != "true" {
		t.Fatalf("close is not release: %+v %v", obs, err)
	}
	t.Logf("reference only: %+v", s.Counts)
}

type publicationAdapter struct {
	live   bool
	last   []c.Mark
	resets int
}

func (a *publicationAdapter) Reset(context.Context) error {
	a.live = false
	a.last = nil
	a.resets++
	return nil
}

func (a *publicationAdapter) Apply(_ context.Context, cmd string) error {
	a.last = []c.Mark{{Kind: c.Read, Name: "Observe"}}
	switch cmd {
	case "Poll":
	case "Publish":
		a.live = true
		a.last = append(a.last, c.Mark{Kind: c.Effect, Name: "Write"})
	default:
		return c.ErrUnavailable
	}
	return nil
}

func (a *publicationAdapter) Observe(context.Context) (c.Observation, error) {
	phase, live := "Empty", "false"
	if a.live {
		phase, live = "Live", "true"
	}
	cost := uint64(len(a.last))
	return c.Observation{State: c.Fields{"live": live, "phase": phase}, Marks: a.last, Cost: &cost}, nil
}

func TestConformanceTemporalBridge(t *testing.T) {
	dir := toolsModule(t)
	source := traceGate + `
//go4t:progress Publish
//go4t:when pending
//go4t:eventually finished
func pending(s State) Bool { s == Empty }
func finished(s State) Bool { s == Live }
`
	file := toolsWrite(t, filepath.Join(dir, "publish.gt"), source)
	info, s := traceCLI(t, dir, file, "Publish", "suite", verify.Exhaustive, 0)
	search, before := progressCLI(t, dir, verify.Counterexample, 1, file, "--progress", "Publish")
	witness := toolsWrite(t, filepath.Join(dir, "failure.json"), before)
	_, after := progressCLI(t, dir, verify.Counterexample, 1, file, "--progress", "Publish", "--replay", witness)
	plan := replay.Plan[c.Observation]{Test: t.Name(), TargetBuild: "publisher-v1", AdapterBuild: "memory-v1", PlanBuild: "poll-v1", SuiteDigest: info.Digest, ProgressSubject: search.Subject, Commands: s.Alphabet, Timeout: time.Second, Project: func(v c.Observation) (c.Observation, error) { return v, nil }}
	adapter := new(publicationAdapter)
	all, err := replay.Conform(context.Background(), s, plan, adapter, nil)
	if err != nil || all.Outcome != replay.Matched || all.Verdict != verify.Tested || all.Coverage.Matched != 3 {
		t.Fatalf("cover: %+v: %v", all, err)
	}
	commands := []string{"Poll", "Poll", "Poll"}
	u, run, err := replay.ConformLoop(context.Background(), s, plan, adapter, []byte(before), []byte(after), commands, 3)
	if err != nil || u.Outcome != replay.Prepared || !slices.Equal(u.Commands, commands) {
		t.Fatalf("unfold: %+v %v", u, err)
	}
	if err != nil || run.Verdict != verify.Tested || run.Outcome != replay.Matched || run.Coverage.Matched != 1 || run.Coverage.Commands != 3 || run.Coverage.Model.Transitions != 3 {
		t.Fatalf("finite: %+v %v", run, err)
	}
	tampered := strings.Replace(after, `"loop":["Poll"]`, `"loop":["Publish"]`, 1)
	resets := adapter.resets
	if u, _, err := replay.ConformLoop(context.Background(), s, plan, adapter, []byte(before), []byte(tampered), commands, 3); err == nil || u.Outcome != replay.Invalid || resets != adapter.resets {
		t.Fatal("substituted lasso accepted")
	}
}

func TestConformanceFlagIsolation(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), traceGate)
	for _, args := range [][]string{{"--coverage", "transitions"}, {"--steps", "1"}, {"--emit-traces", "foo"}, {"--conformance", "Publish"}, {"--conformance", "Publish", "--emit-traces", "."}, {"--conformance", "Publish", "--emit-traces", "foo", "--coverage", "invalid"}, {"--conformance", "Publish", "--progress", "Publish", "--emit-traces", "foo"}, {"--conformance", "Publish", "--emit-traces", "foo", "--invariant", "safe"}, {"--conformance", "Publish", "--emit-traces", "foo", "--replay", "x"}, {"--conformance", "Publish", "--emit-traces", "foo", "--edges", "-1"}} {
		if out, _, code := toolsCommand(t, dir, "", append([]string{"explore", "model.gt"}, args...)...); code == 0 || out != "" {
			t.Fatalf("unexpected success: %v %s", args, out)
		}
	}
}
