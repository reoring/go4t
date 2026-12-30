//go:build conformancepoc

package finalizer_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	poc "github.com/reoring/go4t/cmd/go4t/testdata/conformance"
	"github.com/reoring/go4t/replay"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/reach"
	"github.com/reoring/go4t/verify/simulation"
)

// Equal ordinals compete on the same clock, but each fixture advances in
// command order. A Reconcile and its readback are one indivisible action.
func observationRun(t *testing.T, tape *decision.Tape, names []string, total int) ([]simulation.Tick, [][]confBoundary) {
	t.Helper()
	ctx := t.Context()
	queue := make([]simulation.Action, 0, total)
	seen := make([][]confBoundary, len(names))
	for i, name := range names {
		path := confScenarios[name]
		a := confAdapter{t: t}
		seen[i] = make([]confBoundary, 0, len(path)+1)
		for j := 0; j <= len(path); j++ {
			cmd := "initial"
			if j > 0 {
				cmd = path[j-1]
			}
			id := fmt.Sprintf("%s/%d/%s", name, j, cmd)
			result := confSteps[cmd].result
			queue = append(queue, simulation.Action{
				ID: id, At: int64(j), Fault: result == "lost" || result == "read-error" || result == "rejected",
				Do: func(_ int64) ([]simulation.Action, error) {
					if len(seen[i]) != j {
						return nil, fmt.Errorf("%s out of order after %d checkpoints", id, len(seen[i]))
					}
					var err error
					if j == 0 {
						err = a.Reset(ctx)
					} else {
						err = a.Apply(ctx, cmd)
					}
					if err != nil {
						return nil, fmt.Errorf("%s: %w", id, err)
					}
					b, err := a.Observe(ctx)
					if err != nil {
						return nil, fmt.Errorf("%s readback: %w", id, err)
					}
					seen[i] = append(seen[i], b)
					return nil, nil
				},
			})
		}
	}
	ticks, err := simulation.Run(ctx, queue, tape, simulation.Policy{
		TimeMode: "idle", MaxSteps: total, MaxPending: total, MaxFaults: total, MaxTime: int64(total),
	})
	if err != nil {
		t.Fatalf("INCONCLUSIVE running finalizer queue: %v", err)
	}
	if err := tape.Finish(); err != nil {
		t.Fatal(err)
	}
	if len(ticks) != total {
		t.Fatalf("INCONCLUSIVE: executed %d/%d actions", len(ticks), total)
	}
	return ticks, seen
}

func TestAdequacyFinalizer(t *testing.T) {
	names := []string{"committed", "queued", "async", "uid", "rv"}
	paths := make([][]string, len(names))
	events := make([][]string, len(names))
	total, grouped := len(names), 0
	for i, name := range names {
		paths[i] = confScenarios[name]
		total += len(paths[i])
		for _, cmd := range paths[i] {
			group := strings.Fields(confSteps[cmd].events)
			events[i] = append(events[i], group...)
			if len(group) > 1 {
				grouped++
			}
		}
	}
	ref := poc.LoadFinalizer(t, "../..")
	rows := ref.Replay(t, events)
	tape := decision.Generate(15, nil)
	ticks, first := observationRun(t, tape, names, total)
	choices := tape.Entries()
	replayed, fresh := observationRun(t, decision.Strict(choices), names, total)
	if len(choices) != total || !slices.Equal(ticks, replayed) {
		t.Fatalf("%d decisions for %d actions: generated %v, replayed %v", len(choices), total, ticks, replayed)
	}

	// Compare the full call traces, results, costs and durable projections.
	// In particular, the queued grant must survive restart until late-delivery
	// (which itself requires ErrClosed), and stable must perform only reads.
	var unacked, rejected []string
	// Raw controller observations are not inferred from the transitions
	// traversed. In particular a grouped Observe + Submit has no readback
	// between these two events.
	plan, err := reach.NewPlan("finalizer-v1/observations",
		reach.Site[confBoundary]{Name: "commit-without-ack", Kind: reach.Reachable, When: func(b confBoundary) bool {
			for _, c := range b.calls {
				if c.committed && !c.acknowledged {
					return true
				}
			}
			return false
		}},
		reach.Site[confBoundary]{Name: "held-on-conflict", Kind: reach.Always, When: func(b confBoundary) bool { return b.result == "rejected" }, Check: func(b confBoundary) bool { return b.state.held }},
		reach.Site[confBoundary]{Name: "inside-group", Kind: reach.Occurs, Event: "Observe"},
	)
	must(t, err)
	var samples []*reach.Tracker[confBoundary]
	compared := 0
	for i, path := range paths {
		sample := plan.Sample(names[i])
		samples = append(samples, sample)
		if len(first[i]) != len(path)+1 || len(fresh[i]) != len(first[i]) {
			t.Fatalf("INCONCLUSIVE %s: %d generated and %d replayed observations for %d commands", names[i], len(first[i]), len(fresh[i]), len(path))
		}
		at := 0
		for j, b := range first[i] {
			cmd, before := "initial", rows[i][at]
			if j > 0 {
				cmd = path[j-1]
				at += len(strings.Fields(confSteps[cmd].events))
			}
			want := confExpected(cmd, before, rows[i][at])
			if d := confCompare(cmd, want, b); d != (poc.Difference{}) {
				t.Fatalf("%s/%d model: %+v; want %+v, got %+v", names[i], j, d, want, b)
			}
			if d := confCompare(cmd, b, fresh[i][j]); d != (poc.Difference{}) {
				t.Fatalf("%s/%d strict replay: %+v; first %+v, fresh %+v", names[i], j, d, b, fresh[i][j])
			}
			compared++
			sample.Observe(b)
			if j > 0 {
				group := strings.Fields(confSteps[cmd].events)
				if len(group) == 1 {
					must(t, sample.Edge(first[i][j-1], group[0], true))
				}
			}
			for _, call := range b.calls {
				if call.delivered && call.committed && !call.acknowledged && b.result == "lost" {
					unacked = append(unacked, call.op)
				}
				if call.op == "Patch" && call.delivered && !call.committed && !call.acknowledged && b.result == "rejected" && b.state.held {
					rejected = append(rejected, call.value)
				}
			}
		}
	}
	if !slices.Equal(unacked, []string{"Apply", "Close"}) || !slices.Equal(rejected, []string{"stale-uid", "stale-rv"}) {
		t.Fatalf("committed without acknowledgement: %v; rejected with finalizer held: %v", unacked, rejected)
	}

	report, err := plan.Merge(samples...)
	must(t, err)
	lost, held, hiddenSite := report.Sites["commit-without-ack"], report.Sites["held-on-conflict"], report.Sites["inside-group"]
	if report.States != uint64(compared) || lost.Status != reach.Reached || lost.Hits != 2 || held.Status != reach.Tested || held.Hits != 2 || hiddenSite.Status != reach.NotObserved {
		t.Fatalf("invalid tracker credits: %+v", report)
	}
	t.Logf("readbacks=%d, unacked commits=%d, held on rejection=%d/%d, inside-group Observe=%s", report.States, lost.Hits, held.Hits, held.Checks, hiddenSite.Status)
	file, pin := confGenerate(t, ref)
	result := confRunAPI(t, file, pin, "finalizer-v1", paths)
	cov := result.Coverage
	if result.Outcome != replay.Matched || result.Verdict != verify.Tested || cov.Traces != len(names) || cov.Commands != total-len(names) || cov.Checkpoints != compared || cov.Checkpoints != 45 || cov.Model.Transitions != 11220 || cov.Traversed != 59 || cov.Observed != 13 || cov.Matched != 13 {
		t.Fatalf("independent conformance: %+v", result)
	}
	// Isolate Observe -> Submit: the intermediate Observe checkpoint is
	// deliberately unavailable. Neither grouped edge earns direct credit.
	probe := confRunAPI(t, file, pin, "finalizer-v1", [][]string{{"protect"}})
	hidden := probe.Coverage
	if probe.Outcome != replay.Matched || probe.Verdict != verify.Tested || hidden.Checkpoints != 2 || hidden.Traversed != 2 || hidden.Observed != 0 || hidden.Matched != 0 {
		t.Fatalf("unseen intermediate credited: %+v", probe)
	}
	t.Logf("TESTED: %d scenarios, %d/%d fresh strict checkpoints including resets, %d/%d grouped commands; committed without ack %v, rejected %v", cov.Traces, compared, total, grouped, cov.Commands, unacked, rejected)
	t.Logf("API: %d/%d checkpoints, distinct edges traversed %d/%d, directly observed %d/%d traversed, matched %d/%d observed; protect alone: %d/%d edges observed", cov.Checkpoints, total, cov.Traversed, cov.Model.Transitions, cov.Observed, cov.Traversed, cov.Matched, cov.Observed, hidden.Observed, hidden.Traversed)
}
