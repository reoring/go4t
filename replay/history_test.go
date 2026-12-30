package replay_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/replay"
	c "github.com/reoring/go4t/verify/conformance"
)

func grantHistoryPlan(t *testing.T) (*c.Suite, replay.Plan[c.Observation]) {
	t.Helper()
	commands := []string{"grant", "revoke", "restart", "regrant", "prepare", "commit"}
	transitions := map[string]map[string]string{
		"new":     {"grant": "ready", "restart": "new"},
		"ready":   {"revoke": "revoked", "restart": "ready", "prepare": "pending"},
		"revoked": {"restart": "revoked", "regrant": "ready"},
		"pending": {"revoke": "revoked", "restart": "ready", "commit": "ready"},
	}
	step := func(phase string, cmd int) string { return transitions[phase][commands[cmd]] }
	model := c.Model[string]{
		Initial: "new", Events: commands, Step: step,
		Allowed: func(phase string, cmd int) bool { return step(phase, cmd) != "" },
		Observe: func(phase string) c.Fields { return c.Fields{"phase": phase} },
		Checkpoints: func(_ string, cmd int, _ string) ([]c.Mark, *uint64) {
			if commands[cmd] == "commit" {
				return []c.Mark{{Kind: c.Effect, Name: "commit", Target: "current"}}, nil
			}
			return nil, nil
		},
	}
	id := c.Identity{Name: "grants", Tool: "history-test-1", Subject: strings.Repeat("a", 64)}
	g := c.Generate(context.Background(), model, id, c.Limits{Depth: -1})
	if g.Suite == nil {
		t.Fatalf("generate: %+v", g)
	}
	return g.Suite, replay.Plan[c.Observation]{
		Test: t.Name(), TargetBuild: "grant-1", AdapterBuild: "fixture-1", PlanBuild: "identity-1",
		SuiteDigest: g.Suite.Digest, Commands: commands, Timeout: 5 * time.Second,
		Project: func(o c.Observation) (c.Observation, error) { return o, nil },
	}
}

// Restart restores even a revoked grant. Regrant must replace the cached
// target; prepare only stages it, and commit is the first visible effect.
type grantFixture struct {
	guarded, alwaysWrong bool
	resets               int
	issued, cached       int
	pending, committed   int
	revoked              bool
}

func (a *grantFixture) Reset(context.Context) error {
	*a = grantFixture{guarded: a.guarded, alwaysWrong: a.alwaysWrong, resets: a.resets + 1}
	return nil
}

func (a *grantFixture) Apply(_ context.Context, command string) error {
	a.committed = 0
	active := a.issued != 0 && !a.revoked
	switch {
	case command == "grant" && a.issued == 0, command == "regrant" && a.revoked:
		a.issued, a.revoked = a.issued+1, false
		if a.guarded || a.cached == 0 {
			a.cached = a.issued
		}
	case command == "revoke" && active:
		a.revoked, a.cached, a.pending = true, 0, 0
	case command == "restart":
		a.cached, a.pending = a.issued, 0
	case command == "prepare" && active && a.pending == 0:
		a.pending = a.cached
	case command == "commit" && a.pending != 0:
		a.committed, a.pending = a.pending, 0
	default:
		return c.ErrUnavailable
	}
	return nil
}

func (a *grantFixture) Observe(context.Context) (c.Observation, error) {
	phase := "ready"
	switch {
	case a.issued == 0:
		phase = "new"
	case a.revoked:
		phase = "revoked"
	case a.pending != 0:
		phase = "pending"
	}
	o := c.Observation{State: c.Fields{"phase": phase}}
	if a.committed != 0 {
		target := "current"
		if a.alwaysWrong || a.committed != a.issued {
			target = "private-old-target"
		}
		o.Marks = []c.Mark{{Kind: c.Effect, Name: "commit", Target: target}}
	}
	return o, nil
}

func TestDistinguishStaleGrant(t *testing.T) {
	s, p := grantHistoryPlan(t)
	ctx := context.Background()
	a := new(grantFixture)
	cover, err := replay.Conform(ctx, s, p, a, nil)
	if err != nil || cover.Outcome != replay.Matched || cover.Coverage.Matched != 10 || s.Counts.Transitions != 10 {
		t.Fatalf("shortest-prefix cover: %+v, %v", cover, err)
	}
	before := a.resets
	// Reusing a scratch map must not change the facts of earlier prefixes.
	facts := make(map[string]bool)
	opts := replay.HistoryOptions{MaxPrefix: 4, MaxSuffix: 2, MaxRuns: 1000, MaxContrasts: 2, Facts: func() map[string]bool {
		facts["generationMatches"] = a.cached != 0 && a.cached == a.issued
		facts["grantFresh"] = facts["generationMatches"] && !a.revoked
		facts["prepared"] = a.pending != 0
		return facts
	}}
	r, err := replay.Distinguish(ctx, s, p, a, opts)
	if err != nil || r.Outcome != replay.Diverged || r.RunBound || !r.ContrastBound || len(r.Contrasts) != 2 || r.Runs != a.resets-before {
		t.Fatalf("history: %+v, %v, resets=%d", r, err, a.resets-before)
	}
	if !slices.Equal(r.Contrasts[0].Left, []string{"grant"}) || slices.Equal(r.Contrasts[0].Left, r.Contrasts[1].Left) {
		t.Fatalf("expected two different controls in BFS order: %+v", r.Contrasts)
	}
	for _, pair := range r.Contrasts {
		want := c.Difference{Kind: "WRONG_TARGET", Field: "target", Operation: "commit"}
		if !slices.Equal(pair.Right, []string{"grant", "revoke", "restart", "regrant"}) ||
			!slices.Equal(pair.Suffix, []string{"prepare", "commit"}) || pair.Difference != want ||
			pair.BeforeLeft["prepared"] || pair.BeforeRight["prepared"] {
			t.Fatalf("wrong separator: %+v", pair)
		}
	}
	got := replay.Suggest(r.Contrasts, 100)
	if !slices.EqualFunc(got.Alternatives, [][]string{{"generationMatches"}, {"grantFresh"}}, slices.Equal[[]string]) {
		t.Fatalf("expected pre-suffix facts, got %+v", got)
	}
	raw, err := json.Marshal(r)
	if err != nil || strings.Contains(string(raw), "grantFresh") || strings.Contains(string(raw), "private-old-target") {
		t.Fatalf("private evidence in history: %s, %v", raw, err)
	}
}

func TestDistinguishNoSplit(t *testing.T) {
	s, p := grantHistoryPlan(t)
	for _, tc := range []struct {
		name string
		a    grantFixture
		opts replay.HistoryOptions
	}{
		{"guarded", grantFixture{guarded: true}, replay.HistoryOptions{MaxPrefix: 4, MaxSuffix: 2, MaxRuns: 1000}},
		{"shared failure", grantFixture{alwaysWrong: true}, replay.HistoryOptions{MaxPrefix: 4, MaxSuffix: 2, MaxRuns: 1000}},
		{"too short", grantFixture{}, replay.HistoryOptions{MaxPrefix: 4, MaxSuffix: 1, MaxRuns: 1000}},
		{"run cap", grantFixture{}, replay.HistoryOptions{MaxPrefix: 4, MaxSuffix: 2, MaxRuns: 3}},
	} {
		r, err := replay.Distinguish(context.Background(), s, p, &tc.a, tc.opts)
		if err != nil || r.Outcome != replay.Inconclusive || len(r.Contrasts) != 0 || !r.Bounded || r.Runs != tc.a.resets {
			t.Fatalf("%s: %+v, %v, resets=%d", tc.name, r, err, tc.a.resets)
		}
		if tc.name == "run cap" {
			if !r.RunBound || r.Runs != tc.opts.MaxRuns {
				t.Fatalf("run budget: %+v", r)
			}
		} else if r.RunBound || r.Pairs == 0 {
			t.Fatalf("%s: no complete comparisons: %+v", tc.name, r)
		}
	}
}

type groupedGrants struct {
	grantFixture
	events map[string][]string
}

func (a *groupedGrants) Apply(ctx context.Context, command string) error {
	events, ok := a.events[command]
	if !ok {
		return c.ErrUnavailable
	}
	for _, event := range events {
		if err := a.grantFixture.Apply(ctx, event); err != nil {
			return err
		}
	}
	return nil
}

func TestDistinguishGroupedCommands(t *testing.T) {
	s, p := grantHistoryPlan(t)
	a := &groupedGrants{events: map[string][]string{
		"restored": {"grant", "revoke", "restart", "regrant"}, "fresh": {"grant"},
		"flush": {"prepare", "commit"}, "publish": {"prepare", "commit"},
	}}
	p.Commands = []string{"restored", "fresh", "flush", "publish", "disabled"}
	p.PlanBuild = "grouped-1"
	p.Expand = func(row int, cmd string) (replay.Expansion, bool) {
		setup := cmd == "restored" || cmd == "fresh"
		events, ok := a.events[cmd]
		return replay.Expansion{Events: events}, ok && setup == (row == 0)
	}
	r, err := replay.Distinguish(context.Background(), s, p, a, replay.HistoryOptions{MaxPrefix: 1, MaxSuffix: 1, MaxRuns: 10, MaxContrasts: 2})
	if err != nil || r.Outcome != replay.Diverged || len(r.Contrasts) != 1 {
		t.Fatalf("grouped: %+v, %v", r, err)
	}
	pair := r.Contrasts[0]
	if !slices.Equal(pair.Left, []string{"fresh"}) || !slices.Equal(pair.Right, []string{"restored"}) || !slices.Equal(pair.Suffix, []string{"flush"}) {
		t.Fatalf("wrong orientation or tie-break: %+v", pair)
	}
}
