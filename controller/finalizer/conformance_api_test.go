//go:build conformancepoc

package finalizer_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	poc "github.com/reoring/go4t/cmd/go4t/testdata/conformance"
	"github.com/reoring/go4t/replay"
	"github.com/reoring/go4t/verify"
	c "github.com/reoring/go4t/verify/conformance"
)

func confGenerate(t *testing.T, r *poc.Reference) (string, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "review")
	out, err := exec.CommandContext(t.Context(), r.CLI, "explore", r.Source, "--conformance", "Cleanup", "--emit-traces", dir).CombinedOutput()
	if err != nil {
		t.Fatalf("generate: %v: %s", err, out)
	}
	var report struct {
		Digest string `json:"suite_sha256"`
	}
	must(t, json.Unmarshal(out, &report))
	return filepath.Join(dir, "suite.json"), report.Digest
}

func confPlan(t *testing.T, file, pin, build string) (*c.Suite, replay.Plan[confBoundary]) {
	t.Helper()
	data, err := os.ReadFile(file)
	must(t, err)
	suite, err := replay.DecodeSuite(data, pin)
	must(t, err)
	plan := replay.Plan[confBoundary]{
		Test: t.Name(), TargetBuild: build, AdapterBuild: "wire-v1", PlanBuild: "checkpoint-v1", SuiteDigest: pin, Timeout: 15 * time.Second,
		Project: func(b confBoundary) (c.Observation, error) {
			s := b.state
			calls := uint64(b.api + b.provider)
			o := c.Observation{State: c.Fields{"owner": s.owner, "receipt": s.receipt, "held": strconv.FormatBool(s.held), "database": strconv.FormatBool(s.database), "valid": strconv.FormatBool(s.valid), "binding": strconv.FormatBool(s.binding), "queued": strconv.FormatBool(s.queued)}, Cost: &calls}
			for _, call := range b.calls {
				m := c.Mark{Kind: c.Effect, Name: call.op}
				switch call.op {
				case "Primary", "Database", "Current":
					m.Kind = c.Read
				case "Observe":
					m.Kind = c.Read
					m.Name = "ObserveProvider"
				case "Apply", "Close":
					m.Name = "Send" + call.op
				}
				o.Marks = append(o.Marks, m)
			}
			o.Marks = append(o.Marks, confEvidence(b)...)
			return o, nil
		},
		Expand: func(state int, cmd string) (replay.Expansion, bool) {
			step, ok := confSteps[cmd]
			if !ok {
				return replay.Expansion{}, false
			}
			path := strings.Fields(step.events)
			// The expected wire stages and target identities come from the
			// predeclared scenario, not from the observed implementation.
			pre := suite.Rows[state].State
			want := confExpected(cmd, poc.State{Owner: pre["owner"], Receipt: pre["receipt"]}, poc.State{})
			budget := uint64(want.api + want.provider)
			x := replay.Expansion{Events: path, Additional: confEvidence(want), Cost: &budget}
			switch cmd {
			case "lost-apply", "lost-close", "read-error", "stale-uid", "stale-rv", "queue-apply":
				x.Fault = cmd
			}
			return x, true
		},
	}
	for cmd := range confSteps {
		plan.Commands = append(plan.Commands, cmd)
	}
	slices.Sort(plan.Commands)
	return suite, plan
}

func confRunAPI(t *testing.T, file, pin, build string, paths [][]string) replay.ConformanceResult {
	t.Helper()
	suite, plan := confPlan(t, file, pin, build)
	got, err := replay.Conform(t.Context(), suite, plan, &confAdapter{t: t}, paths)
	must(t, err)
	return got
}

// Compare the generated reference with actual controller calls. Each
// source overlay also runs this same adapter and the independent PoC oracle.
func TestConformanceAPI(t *testing.T) {
	file, pin := confGenerate(t, poc.LoadFinalizer(t, "../.."))
	var paths [][]string
	for _, name := range []string{"committed", "queued", "async", "uid", "rv"} {
		paths = append(paths, confScenarios[name])
	}
	got := confRunAPI(t, file, pin, "finalizer-v1", paths)
	if got.Outcome != replay.Matched || got.Verdict != verify.Tested || got.Coverage.Model.Transitions != 11220 || got.Coverage.Checkpoints != 45 || got.Coverage.Traversed != 59 || got.Coverage.Observed != 13 || got.Coverage.Matched != 13 {
		t.Fatalf("grouped boundary conformance: %+v", got)
	}
	t.Logf("Reconcile: %s, coverage %+v", got.Verdict, got.Coverage)
}

// Additional evidence after the ordered model marks records the identity
// and phase of each call. Acknowledgement is independent of commitment.
func confEvidence(b confBoundary) []c.Mark {
	var marks []c.Mark
	for _, call := range b.calls {
		kind := c.Read
		switch call.op {
		case "Apply", "Close", "Patch":
			kind = c.Effect
		}
		marks = append(marks, c.Mark{Kind: kind, Name: call.op, Target: call.target, Value: call.value})
		for i, stage := range []string{"delivered", "committed", "acknowledged"} {
			if [3]bool{call.delivered, call.committed, call.acknowledged}[i] {
				marks = append(marks, c.Mark{Kind: c.Effect, Name: call.op, Target: call.target, Stage: stage})
			}
		}
	}
	if b.result != "" {
		marks = append(marks, c.Mark{Kind: c.Effect, Name: "Reconcile", Value: b.result})
	}
	return marks
}
