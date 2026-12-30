package conformance

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/replay"
	"github.com/reoring/go4t/verify"
	c "github.com/reoring/go4t/verify/conformance"
)

// Keep the independently enumerated PoC as an oracle. This test exercises
// the same implementation through the public, bounded black-box APIs.
func TestHistoryAPI(t *testing.T) {
	ctx := context.Background()
	model := c.Model[string]{
		Initial: "new", Events: historyAlphabet[:],
		Allowed: func(s string, i int) bool { _, ok := historyModel[s][historyAlphabet[i]]; return ok },
		Step:    func(s string, i int) string { return historyModel[s][historyAlphabet[i]].phase },
		Observe: func(s string) c.Fields { return c.Fields{"phase": s} },
		Checkpoints: func(s string, i int, _ string) ([]c.Mark, *uint64) {
			if op := historyModel[s][historyAlphabet[i]]; op.target != "" {
				return []c.Mark{{Kind: c.Effect, Name: "Publish", Target: op.target}}, nil
			}
			return nil, nil
		},
	}
	id := c.Identity{Name: "Rotation", Subject: strings.Repeat("a", 64), Tool: "history-model-v1"}
	generated := c.Generate(ctx, model, id, c.Limits{Depth: -1, States: 16, Edges: 32, Steps: 100})
	if generated.Verdict != verify.Exhaustive || generated.Suite == nil {
		t.Fatalf("generate: %+v", generated)
	}
	s := generated.Suite
	fixture := &historyAdapter{mutant: true}
	plan := replay.Plan[historyObservation]{Test: t.Name(), AdapterBuild: "history-v1", TargetBuild: "stale-v1", PlanBuild: "commit-v1", SuiteDigest: s.Digest, Timeout: 10 * time.Second, Commands: historyAlphabet[:],
		Project: func(o historyObservation) (c.Observation, error) {
			v := c.Observation{State: c.Fields{"phase": o.phase}}
			if o.target != "" {
				v.Marks = []c.Mark{{Kind: c.Effect, Name: "Publish", Target: o.target}}
			}
			return v, nil
		},
	}
	r, err := replay.Conform(ctx, s, plan, fixture, nil)
	if err != nil || r.Verdict != verify.Tested || r.Coverage.Matched != 10 {
		t.Fatalf("ordinary cover: %+v %v", r, err)
	}
	d, err := replay.Distinguish(ctx, s, plan, fixture, replay.HistoryOptions{MaxPrefix: 4, MaxSuffix: 2, MaxRuns: 25000, Facts: func() map[string]bool { return fixture.facts() }})
	if err != nil || len(d.Contrasts) == 0 {
		t.Fatalf("history search: %+v %v", d, err)
	}
	pair := d.Contrasts[0]
	if !slices.Equal(pair.Suffix, []string{"prepare", "commit"}) || pair.Difference.Kind != "WRONG_TARGET" {
		t.Fatalf("wrong separator: %+v", pair)
	}
	hints := replay.Suggest(d.Contrasts, 256)
	if hints.Bounded || !slices.EqualFunc(hints.Alternatives, [][]string{{"generationMatches"}, {"grantFresh"}}, slices.Equal[[]string]) {
		t.Fatalf("unexpected fact alternatives %+v", hints)
	}
	path := slices.Concat([]string{"restart", "restart"}, pair.Right, pair.Suffix)
	short, err := replay.Shrink(ctx, path, func(path []string) (replay.ConformanceResult, error) {
		return replay.Conform(ctx, s, plan, fixture, [][]string{path})
	}, 256)
	if err != nil || !short.Minimal || !slices.Equal(short.Path, []string{"grant", "revoke", "restart", "regrant", "prepare", "commit"}) || short.Result.Difference != pair.Difference {
		t.Fatalf("shrink: %+v, %v", short, err)
	}
	plan.TargetBuild = "guarded-v1"
	fixed, err := replay.Conform(ctx, s, plan, &historyAdapter{}, [][]string{short.Path})
	if err != nil || fixed.Outcome != replay.Matched || fixed.Subject == short.Result.Subject {
		t.Fatalf("guarded control: %+v %v", fixed, err)
	}
	t.Logf("matched edges %d/%d; distinguished %v vs %v with %v (%d runs); alternatives %v; shrunk %v", r.Coverage.Matched, s.Counts.Transitions, pair.Left, pair.Right, pair.Suffix, d.Runs, hints.Alternatives, short.Path)
}
