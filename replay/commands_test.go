package replay_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/reoring/go4t/replay"
	"github.com/reoring/go4t/verify"
	a "github.com/reoring/go4t/verify/abstraction"
	c "github.com/reoring/go4t/verify/conformance"
)

// The implementation-only idle arms two commands without changing the model
// row. Write and retry leave different fixture states with identical futures.
func commandWriter(t *testing.T) (*c.Suite, replay.Plan[c.Observation], replay.Capability[bool]) {
	s, plan := writeSuite(t)
	plan.Commands = []string{"idle", "write", "retry", "stable"}
	cap := replay.Capability[bool]{
		SuiteDigest: s.Digest, PlanBuild: plan.PlanBuild, Commands: plan.Commands,
		Histories: [][]string{{"idle", "retry"}},
		Expand: func(row int, armed bool, cmd string) (bool, replay.Expansion, bool) {
			switch cmd {
			case "idle":
				return true, replay.Expansion{}, row == 0 && !armed
			case "retry":
				cost := uint64(5)
				return false, replay.Expansion{Events: []string{"write", "stable"}, Cost: &cost, Fault: "lost", Additional: []c.Mark{{Kind: c.Effect, Name: "Reply", Stage: "lost"}}}, row == 0 && armed
			case "write":
				return true, replay.Expansion{Events: []string{cmd}}, row == 0 && armed
			default:
				return armed, replay.Expansion{Events: []string{cmd}}, row == 1
			}
		},
	}
	return s, plan, cap
}

func TestCommandsProductBeforeQuotient(t *testing.T) {
	s, p, cap := commandWriter(t)
	ctx := context.Background()
	g := replay.GenerateCommands(ctx, s, cap, a.Limits{States: 4, Edges: 5, Depth: 2})
	if g.Verdict != verify.Exhaustive || g.Counts.States != 4 || g.Counts.Transitions != 5 || g.Counts.Classes != 3 || g.Counts.Edges != 4 {
		t.Fatalf("unexpected product or quotient: %+v", g)
	}
	rows, paths := g.Plan.Rows(), g.Plan.Paths()
	if rows[0].State != rows[1].State || rows[0].Class == rows[1].Class || rows[2].Class != rows[3].Class {
		t.Fatalf("domain split or behavioral merge missing: %+v", rows)
	}
	retry := rows[1].Edges[1]
	if !slices.Equal(retry.Detail, []replay.CommandOrigin{{From: 0, Event: 0}, {From: 1, Event: 1}}) || *retry.Expected.Cost != 5 {
		t.Fatalf("wrong grouped origins or budget: %+v", retry)
	}
	// Neither review data nor caller-owned histories can redirect the run.
	paths[0][0], cap.Histories[0][0], rows[0].Observation["ready"] = "bad", "bad", "true"
	retry.Expansion.Events[0], retry.Expansion.Additional[0].Stage = "bad", "bad"
	*retry.Expected.Cost, retry.Expected.Marks[0].Name, retry.Detail[0].From = 0, "bad", 1
	f := new(writeFixture)
	r, err := replay.ConformCommands(ctx, s, p, f, g.Plan)
	if err != nil || r.Verdict != verify.Tested || r.Outcome != replay.Matched || r.Executed != len(f.applied) || r.Product != 5 || r.ExecutedProduct != 5 || r.Quotient != 4 || r.ExecutedQuotient != 4 ||
		r.Coverage.Mapped != 2 || r.Coverage.Traversed != 2 || r.Coverage.Observed != 2 || r.Coverage.Matched != 2 || r.Coverage.Traces != f.resets || r.Coverage.Checkpoints != f.resets+len(f.applied) {
		t.Fatalf("incomplete cover: %+v, %v", r, err)
	}
	// Count successful applications even when the first grouped readback
	// is unavailable, but credit neither of its two hidden observations.
	p.Project = func(o c.Observation) (c.Observation, error) { o.Cost = nil; return o, nil }
	r, err = replay.ConformCommands(ctx, s, p, new(writeFixture), g.Plan)
	if !errors.Is(err, c.ErrUnavailable) || r.Verdict != "" || r.Outcome != replay.Inconclusive || r.Executed != 2 || r.ExecutedProduct != 2 || r.Coverage.Traversed != 2 || r.Coverage.Observed != 0 || r.Coverage.Matched != 0 {
		t.Fatalf("grouped readback: %+v, %v", r, err)
	}
	r, err = replay.ConformCommands(ctx, s, p, &writeFixture{fail: c.ErrRejected}, g.Plan)
	if err != nil || r.Outcome != replay.Diverged || r.Executed != 0 || r.Coverage.Commands != 1 || r.Coverage.Mapped != 2 || r.Coverage.Traversed != 0 {
		t.Fatalf("rejection counted as execution: %+v, %v", r, err)
	}
}

// The exact same (suite row, command) has a tighter budget on the second
// visit. A cache keyed only by the suite row would miss this regression.
func TestCommandsUseCapabilityAtExecution(t *testing.T) {
	s, p := writeSuite(t)
	p.Commands = []string{"idle"}
	cap := replay.Capability[bool]{
		SuiteDigest: s.Digest, PlanBuild: p.PlanBuild, Commands: p.Commands,
		Histories: [][]string{{"idle", "idle"}},
		Expand: func(_ int, armed bool, _ string) (bool, replay.Expansion, bool) {
			if !armed {
				return true, replay.Expansion{}, true
			}
			return false, replay.Expansion{Cost: new(uint64), Fault: "armed"}, true
		},
	}
	ctx := context.Background()
	g := replay.GenerateCommands(ctx, s, cap, a.Limits{Depth: -1})
	if g.Plan == nil || g.Counts.Classes != 2 {
		t.Fatalf("lost budget distinction: %+v", g)
	}
	f := new(writeFixture)
	p.Project = func(o c.Observation) (c.Observation, error) {
		if len(f.applied) == 2 {
			*o.Cost = 1
		}
		return o, nil
	}
	r, err := replay.ConformCommands(ctx, s, p, f, g.Plan)
	if err != nil || r.Outcome != replay.Diverged || r.Trace != 0 || r.Prefix != 2 || r.Difference.Kind != "COST_REGRESSION" || r.Difference.Fault != "armed" ||
		r.ExecutedProduct != 2 || r.Coverage.Mapped != 0 || r.Coverage.Observed != 0 {
		t.Fatalf("state-dependent budget ignored: %+v, %v", r, err)
	}
}

func TestCommandsRejectDriftBeforeReset(t *testing.T) {
	for _, mode := range []string{"suite", "build", "alphabet", "next", "enabled", "disabled", "word", "fault", "mark", "cost", "expander"} {
		t.Run(mode, func(t *testing.T) {
			s, p, cap := commandWriter(t)
			ctx := context.Background()
			original, changed := cap.Expand, false
			cap.Expand = func(row int, q bool, cmd string) (bool, replay.Expansion, bool) {
				next, x, ok := original(row, q, cmd)
				if changed && cmd == "retry" {
					switch mode {
					case "next":
						next = !next
					case "enabled":
						ok = true
					case "disabled":
						ok = false
					case "word":
						x.Events = x.Events[:1]
					case "fault":
						x.Fault = "other"
					case "mark":
						x.Additional[0].Stage = "ack"
					case "cost":
						*x.Cost = 4
					}
				}
				return next, x, ok
			}
			g := replay.GenerateCommands(ctx, s, cap, a.Limits{Depth: -1})
			if g.Plan == nil {
				t.Fatal(g.Reason)
			}
			changed = true
			switch mode {
			case "suite":
				s.Rows[0].Edges[0].To = 0
			case "build":
				p.PlanBuild = "different"
			case "alphabet":
				p.Commands[0], p.Commands[1] = p.Commands[1], p.Commands[0]
			case "expander":
				p.Expand = func(int, string) (replay.Expansion, bool) { return replay.Expansion{}, false }
			}
			f := new(writeFixture)
			r, err := replay.ConformCommands(ctx, s, p, f, g.Plan)
			if err == nil || r.Outcome != replay.Invalid || r.Verdict != "" || f.resets != 0 {
				t.Fatalf("drift reached adapter: %+v, %v", r, err)
			}
		})
	}
}

func TestCommandsNoPartialPlan(t *testing.T) {
	s, _, cap := commandWriter(t)
	ctx := context.Background()
	for _, limits := range []a.Limits{{Depth: 1}, {States: 3, Depth: -1}, {Edges: 4, Depth: -1}, {Depth: -1, LiftSteps: 5}, {Depth: -1, Certificate: 1}} {
		if g := replay.GenerateCommands(ctx, s, cap, limits); g.Verdict != verify.Bounded || g.Plan != nil {
			t.Fatalf("limit %+v published a plan: %+v", limits, g)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if g := replay.GenerateCommands(canceled, s, cap, a.Limits{Depth: -1}); g.Verdict != verify.Bounded || g.Plan != nil {
		t.Fatalf("canceled: %+v", g)
	}
	for _, path := range [][]string{{"write"}, {"idle", "write", "missing"}} {
		cap.Histories = [][]string{path}
		if g := replay.GenerateCommands(ctx, s, cap, a.Limits{Depth: -1}); g.Verdict != verify.Unsupported || g.Plan != nil {
			t.Fatalf("unavailable history: %+v", g)
		}
	}
}

func TestCommandsRetainStaleGrantSeparator(t *testing.T) {
	s, plan := grantHistoryPlan(t)
	cap := plan.Capability()
	cap.Histories = [][]string{{"grant", "prepare", "commit"}, {"grant", "revoke", "restart", "regrant", "prepare", "commit"}}
	ctx := context.Background()
	g := replay.GenerateCommands(ctx, s, cap, a.Limits{Depth: -1})
	if g.Plan == nil {
		t.Fatal(g.Reason)
	}
	r, err := replay.ConformCommands(ctx, s, plan, new(grantFixture), g.Plan)
	if err != nil || r.Outcome != replay.Diverged || r.Trace != 1 || r.Prefix != 6 || r.Difference.Kind != "WRONG_TARGET" {
		t.Fatalf("lost retained history: %+v, %v", r, err)
	}
	r, err = replay.ConformCommands(ctx, s, plan, &grantFixture{guarded: true}, g.Plan)
	if err != nil || r.Verdict != verify.Tested || r.Coverage.Matched != 10 {
		t.Fatalf("guarded history: %+v, %v", r, err)
	}
}
