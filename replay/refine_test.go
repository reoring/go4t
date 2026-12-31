package replay_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/replay"
	c "github.com/reoring/go4t/verify/conformance"
)

// Images contain the fixture, not the store, borrowed readbacks or counters.
// Record commands following actual resets separately from restored branches.
type snapshotGrant struct {
	grantFixture
	images                  map[int]grantFixture
	saves, restores, frees  int
	fresh                   [][]string
	restored, distinctWrong bool
	corrupt                 bool
	mark                    [1]c.Mark
}

func (a *snapshotGrant) Reset(ctx context.Context) error {
	a.restored = false
	a.fresh = append(a.fresh, nil)
	return a.grantFixture.Reset(ctx)
}

func (a *snapshotGrant) Apply(ctx context.Context, cmd string) error {
	if !a.restored {
		i := len(a.fresh) - 1
		a.fresh[i] = append(a.fresh[i], cmd)
	}
	return a.grantFixture.Apply(ctx, cmd)
}

func (a *snapshotGrant) Observe(ctx context.Context) (c.Observation, error) {
	o, err := a.grantFixture.Observe(ctx)
	if len(o.Marks) != 0 {
		a.mark[0] = o.Marks[0]
		if a.distinctWrong && a.committed != a.issued {
			a.mark[0].Target = "private-other-target"
		}
		o.Marks = a.mark[:]
	}
	return o, err
}

func (a *snapshotGrant) Save(context.Context) (int, error) {
	if a.images == nil {
		a.images = make(map[int]grantFixture)
	}
	a.saves++
	a.images[a.saves] = a.grantFixture
	return a.saves, nil
}

func (a *snapshotGrant) Restore(_ context.Context, token int) error {
	image, ok := a.images[token]
	if !ok {
		return errors.New("restored an unknown token")
	}
	image.resets = a.resets
	if a.corrupt && image.issued > 1 {
		image.cached = image.issued - 1
	}
	a.restored = true
	a.restores++
	a.grantFixture = image
	return nil
}

func (a *snapshotGrant) Release(ctx context.Context, token int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, ok := a.images[token]; !ok {
		return errors.New("released an unknown token")
	}
	delete(a.images, token)
	a.frees++
	return nil
}

func (a *snapshotGrant) check(t *testing.T, r replay.RefineResult) {
	t.Helper()
	if len(a.images) != 0 || a.saves != a.frees || r.Releases != a.frees || r.Saves != a.saves || r.Restores != a.restores ||
		r.Runs != a.resets+a.restores || a.resets != 1+r.Confirmations {
		t.Fatalf("work or live tokens: %+v; live=%d saved=%d freed=%d restores=%d resets=%d", r, len(a.images), a.saves, a.frees, a.restores, a.resets)
	}
}

func grantRefinement(a *snapshotGrant) replay.RefineOptions {
	scratch := make(map[string]bool)
	return replay.RefineOptions{
		HistoryOptions: replay.HistoryOptions{MaxPrefix: 4, MaxSuffix: 2, MaxRuns: 1000, MaxContrasts: 2, Facts: func() map[string]bool {
			scratch["private-current"] = a.cached != 0 && a.cached == a.issued
			scratch["private-prepared"] = a.pending != 0
			return scratch
		}},
		MaxSnapshots: 128, MaxConcretePerRow: 128,
	}
}

func TestRefineMatchesDistinguish(t *testing.T) {
	s, p := grantHistoryPlan(t)
	ctx := context.Background()
	control, a := new(snapshotGrant), new(snapshotGrant)
	want, err := replay.Distinguish(ctx, s, p, control, grantRefinement(control).HistoryOptions)
	if err != nil || len(want.Contrasts) != 2 || control.saves != 0 {
		t.Fatalf("reset search: %+v, %v", want, err)
	}
	r, err := replay.Refine(ctx, s, p, a, grantRefinement(a))
	a.check(t, r)
	want.Runs += 4
	if err != nil || !reflect.DeepEqual(r.HistoryResult, want) || r.Confirmations != 4 || r.Restores <= r.Saves {
		t.Fatalf("refined %+v, %v; want %+v", r, err, want)
	}
	for i, pair := range r.Contrasts {
		if !slices.Equal(a.fresh[2*i+1], slices.Concat(pair.Left, pair.Suffix)) || !slices.Equal(a.fresh[2*i+2], slices.Concat(pair.Right, pair.Suffix)) ||
			!pair.BeforeLeft["private-current"] || pair.BeforeRight["private-current"] || pair.BeforeLeft["private-prepared"] || pair.BeforeRight["private-prepared"] {
			t.Fatalf("wrong fresh paths or prefix facts: %v, %+v", a.fresh, pair)
		}
	}
}

func TestRefineDistinctWrongEffects(t *testing.T) {
	s, p := grantHistoryPlan(t)
	ctx := context.Background()
	newFixture := func() *snapshotGrant {
		return &snapshotGrant{grantFixture: grantFixture{alwaysWrong: true}, distinctWrong: true}
	}
	control := newFixture()
	ref, err := replay.Distinguish(ctx, s, p, control, grantRefinement(control).HistoryOptions)
	if err != nil || ref.Outcome != replay.Inconclusive || len(ref.Contrasts) != 0 {
		t.Fatalf("reset search changed semantics: %+v, %v", ref, err)
	}
	a := newFixture()
	opts := grantRefinement(a)
	opts.MaxContrasts = 0
	r, err := replay.Refine(ctx, s, p, a, opts)
	a.check(t, r)
	if err != nil || r.Outcome != replay.Diverged || len(r.Contrasts) != 1 || r.Confirmations != 2 || !r.ContrastBound {
		t.Fatalf("two different wrong targets: %+v, %v", r, err)
	}
	pair := r.Contrasts[0]
	wrong := c.Difference{Kind: "WRONG_TARGET", Operation: "commit", Field: "target"}
	if pair.LeftDifference == nil || *pair.LeftDifference != wrong || pair.Difference != wrong ||
		!slices.Equal(pair.Left, []string{"grant"}) || !slices.Equal(pair.Suffix, []string{"prepare", "commit"}) {
		t.Fatalf("lost a wrong effect: %+v", pair)
	}
	raw, err := json.Marshal(r)
	if err != nil || strings.Contains(string(raw), "private-") || !strings.Contains(string(raw), `"left_difference"`) {
		t.Fatalf("unsafe or one-sided report: %s, %v", raw, err)
	}
}

func TestRefineNoSplit(t *testing.T) {
	s, p := grantHistoryPlan(t)
	for _, tc := range []struct {
		name string
		set  func(*snapshotGrant, *replay.RefineOptions)
	}{
		{"guarded", func(a *snapshotGrant, _ *replay.RefineOptions) { a.guarded = true }},
		{"same failure", func(a *snapshotGrant, _ *replay.RefineOptions) { a.alwaysWrong = true }},
		{"short suffix", func(_ *snapshotGrant, o *replay.RefineOptions) { o.MaxSuffix = 1 }},
		{"full store", func(_ *snapshotGrant, o *replay.RefineOptions) { o.MaxSnapshots = 1 }},
		{"one per row", func(_ *snapshotGrant, o *replay.RefineOptions) { o.MaxConcretePerRow = 1 }},
		{"run cap", func(_ *snapshotGrant, o *replay.RefineOptions) { o.MaxRuns = 2 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := new(snapshotGrant)
			opts := grantRefinement(a)
			tc.set(a, &opts)
			r, err := replay.Refine(context.Background(), s, p, a, opts)
			a.check(t, r)
			if err != nil || !r.Bounded || r.Outcome != replay.Inconclusive || len(r.Contrasts) != 0 || r.Confirmations != 0 ||
				r.Saves > opts.MaxSnapshots || r.Saves > len(s.Rows)*opts.MaxConcretePerRow || r.RunBound != (opts.MaxRuns == 2) || r.Runs > opts.MaxRuns {
				t.Fatalf("unconfirmed result or over budget: %+v, %v", r, err)
			}
			if opts.MaxSnapshots > 1 && opts.MaxConcretePerRow > 1 && !r.RunBound && r.Pairs == 0 {
				t.Fatalf("no comparisons: %+v", r)
			}
		})
	}
}

func TestRefineSnapshotDrift(t *testing.T) {
	s, p := grantHistoryPlan(t)
	for _, bothWrong := range []bool{false, true} {
		a := &snapshotGrant{grantFixture: grantFixture{guarded: true, alwaysWrong: bothWrong}, distinctWrong: bothWrong, corrupt: true}
		opts := grantRefinement(a)
		opts.Facts = nil // only the commit reveals the corrupted cache
		r, err := replay.Refine(context.Background(), s, p, a, opts)
		a.check(t, r)
		if !errors.Is(err, replay.ErrSnapshotDrift) || r.Outcome != replay.Inconclusive || len(r.Contrasts) != 0 || r.Confirmations != 2 {
			t.Fatalf("both wrong=%t: drift escaped: %+v, %v", bothWrong, r, err)
		}
	}
}

type groupedSnapshotGrant struct {
	*snapshotGrant
	events map[string][]string
}

func (a *groupedSnapshotGrant) Apply(ctx context.Context, cmd string) error {
	events, ok := a.events[cmd]
	if !ok {
		return c.ErrUnavailable
	}
	for _, event := range events {
		if err := a.snapshotGrant.Apply(ctx, event); err != nil {
			return err
		}
	}
	return nil
}

func TestRefineGroupedBoundaries(t *testing.T) {
	for _, runs := range []int{5, 6, 7, 9} {
		s, p := grantHistoryPlan(t)
		a := &groupedSnapshotGrant{new(snapshotGrant), map[string][]string{
			"stale": {"grant", "revoke", "restart", "regrant"}, "fresh": {"grant"},
			"flush": {"prepare", "commit"}, "publish": {"prepare", "commit"},
		}}
		p.Commands = []string{"stale", "fresh", "flush", "publish", "disabled"}
		p.PlanBuild = "grouped-snapshots-1"
		seen := make(map[int]map[string]bool)
		p.Expand = func(row int, cmd string) (replay.Expansion, bool) {
			if seen[row] == nil {
				seen[row] = make(map[string]bool)
			}
			if seen[row][cmd] {
				t.Fatalf("re-expanded command %s at row %d", cmd, row)
			}
			seen[row][cmd] = true
			events, ok := a.events[cmd]
			setup := cmd == "stale" || cmd == "fresh"
			return replay.Expansion{Events: events, Fault: "drop"}, ok && setup == (row == 0)
		}
		opts := replay.RefineOptions{HistoryOptions: replay.HistoryOptions{MaxPrefix: 1, MaxSuffix: 1, MaxRuns: runs, MaxContrasts: 2}, MaxSnapshots: 3, MaxConcretePerRow: 2}
		r, err := replay.Refine(context.Background(), s, p, a, opts)
		a.check(t, r)
		if err != nil || r.Saves != 3 || r.Runs > runs || r.RunBound != (runs < 9) {
			t.Fatalf("runs=%d: %+v, %v", runs, r, err)
		}
		if runs < 7 {
			if r.Runs != 5 || r.Confirmations != 0 || r.Outcome != replay.Inconclusive || len(r.Contrasts) != 0 {
				t.Fatalf("partial confirmation: %+v", r)
			}
			continue
		}
		if r.Outcome != replay.Diverged || len(r.Contrasts) != 1 || r.Confirmations != 2 {
			t.Fatalf("lost or repeated separator: %+v", r)
		}
		pair := r.Contrasts[0]
		if !slices.Equal(pair.Left, []string{"fresh"}) || !slices.Equal(pair.Right, []string{"stale"}) || !slices.Equal(pair.Suffix, []string{"flush"}) ||
			pair.LeftDifference != nil || pair.Difference != (c.Difference{Kind: "WRONG_TARGET", Field: "target", Operation: "commit", Fault: "drop"}) {
			t.Fatalf("wrong boundary, orientation or tie: %+v", pair)
		}
	}
}

type interruptedGrant struct {
	*snapshotGrant
	cancel context.CancelFunc
	fault  error
}

func (a *interruptedGrant) Save(ctx context.Context) (int, error) {
	if a.cancel == nil && a.saves == 1 {
		return 0, a.fault
	}
	token, err := a.snapshotGrant.Save(ctx)
	if a.saves == 2 {
		a.cancel() // even this newly returned token is owned by the search
	}
	return token, err
}

func (a *interruptedGrant) Release(ctx context.Context, token int) error {
	if err := a.snapshotGrant.Release(ctx, token); err != nil {
		return err
	}
	if a.cancel != nil && a.frees == 1 {
		return a.fault // still release every other token
	}
	return nil
}

func TestRefineCleanup(t *testing.T) {
	s, p := grantHistoryPlan(t)
	for _, interrupt := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		a := &interruptedGrant{snapshotGrant: new(snapshotGrant), fault: errors.New("snapshot failure")}
		if interrupt {
			a.cancel = cancel
		}
		r, err := replay.Refine(ctx, s, p, a, grantRefinement(a.snapshotGrant))
		cancel()
		if !errors.Is(err, a.fault) || errors.Is(err, context.Canceled) != interrupt || r.Outcome != replay.Inconclusive ||
			len(a.images) != 0 || a.saves != a.frees || r.Saves != 2 || r.Releases != a.frees {
			t.Fatalf("canceled=%t: %+v, %v; live=%d", interrupt, r, err, len(a.images))
		}
	}
}

func TestRefinePinsAndLimits(t *testing.T) {
	s, p := grantHistoryPlan(t)
	ctx := context.Background()
	a := new(snapshotGrant)
	opts := grantRefinement(a)
	opts.MaxSnapshots = 1
	invalid := func(plan replay.Plan[c.Observation], limits replay.RefineOptions) {
		t.Helper()
		r, err := replay.Refine(ctx, s, plan, a, limits)
		if err == nil || r.Outcome != replay.Invalid || a.resets != 0 || a.saves != 0 {
			t.Fatalf("invalid search reached fixture: %+v, %v", r, err)
		}
	}
	stale := p
	stale.SuiteDigest = strings.Repeat("b", 64)
	invalid(stale, opts)
	for _, field := range []*int{&opts.MaxSnapshots, &opts.MaxConcretePerRow, &opts.MaxPrefix, &opts.MaxSuffix, &opts.MaxRuns, &opts.MaxContrasts} {
		original := *field
		*field = -1
		invalid(p, opts)
		if field != &opts.MaxContrasts {
			*field = 0
			invalid(p, opts)
		}
		*field = original
	}
	seen := make(map[string]bool)
	for _, field := range []*string{nil, &p.AdapterBuild, &p.TargetBuild, &p.PlanBuild} {
		var saved string
		if field != nil {
			saved = *field
			*field += "-different"
		}
		r, err := replay.Refine(ctx, s, p, a, opts)
		if err != nil || r.Subject == "" || seen[r.Subject] || r.SuiteDigest != s.Digest || len(a.images) != 0 {
			t.Fatalf("unbound comparison: %+v, %v", r, err)
		}
		seen[r.Subject] = true
		if field != nil {
			*field = saved
		}
	}
}
