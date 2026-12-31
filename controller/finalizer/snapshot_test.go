//go:build conformancepoc

package finalizer_test

import (
	"context"
	"errors"
	"github.com/reoring/go4t/replay"
	"os"
	"slices"
	"testing"

	"github.com/reoring/go4t/cmd/go4t/testdata/conformance"
	"github.com/reoring/go4t/controller/workflow"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// Only between completed commands, with no concurrent writers. The three
// cuts below all have both API objects; only release has an informer image.
// This is not a snapshot of controller-runtime or of a running transaction.
type guidedFinalizerImage struct {
	owner   *confAdapter
	dir     string
	primary corev1.ConfigMap
	db      appsv1.StatefulSet
	cache   *corev1.ConfigMap
	queued  *workflow.Grant
	pending *workflow.Key
	pass    confBoundary
}

func guidedFinalizerCopy[T workflow.Grant | workflow.Key](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func guidedFinalizerSave(a *confAdapter) guidedFinalizerImage {
	t := a.t
	t.Helper()
	s := guidedFinalizerImage{
		owner: a, dir: t.TempDir(), pass: a.pass,
		queued: guidedFinalizerCopy(a.queued), pending: guidedFinalizerCopy(a.pending),
	}
	s.pass.calls = slices.Clone(a.pass.calls)
	must(t, os.CopyFS(s.dir, os.DirFS(a.dir)))
	must(t, a.api.Get(t.Context(), req.NamespacedName, &s.primary))
	must(t, a.api.Get(t.Context(), client.ObjectKeyFromObject(database()), &s.db))
	if a.cache != nil {
		s.cache = &corev1.ConfigMap{}
		must(t, a.cache.Get(t.Context(), req.NamespacedName, s.cache))
	}
	return s
}

func (s *guidedFinalizerImage) restore() {
	a := s.owner
	t := a.t
	t.Helper()
	// Never roll back an open Store or let a branch write into the image.
	// The test owns and removes the image and every branch directory.
	dir := t.TempDir()
	must(t, os.CopyFS(dir, os.DirFS(s.dir)))
	*a = confAdapter{
		t: t, dir: dir, api: fake.NewClientBuilder().WithObjects(s.primary.DeepCopy(), s.db.DeepCopy()).Build(),
		queued: guidedFinalizerCopy(s.queued), pending: guidedFinalizerCopy(s.pending),
	}
	if s.cache != nil {
		a.cache = fake.NewClientBuilder().WithObjects(s.cache.DeepCopy()).Build()
	}
	// Reopen with the adapter's clock. This clears the last command trace,
	// which belongs to the saved observation, not to the next command.
	must(t, a.Apply(t.Context(), "restart"))
	a.pass = s.pass
	a.pass.calls = slices.Clone(s.pass.calls)
}

// The adapter is deliberately opt-in: only the two fixture objects, store,
// in-flight operations and cached read image below can be saved.
type savedFinalizer struct{ *confAdapter }

func (a *savedFinalizer) Save(ctx context.Context) (*guidedFinalizerImage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	image := guidedFinalizerSave(a.confAdapter)
	return &image, nil
}
func (a *savedFinalizer) Restore(ctx context.Context, img *guidedFinalizerImage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if img == nil || img.owner != a.confAdapter {
		return errors.New("invalid finalizer checkpoint")
	}
	img.restore()
	return nil
}
func (a *savedFinalizer) Release(_ context.Context, img *guidedFinalizerImage) error {
	if img == nil || img.owner != a.confAdapter {
		return errors.New("invalid finalizer checkpoint")
	}
	// The test's TempDir cleanup owns the directory lifetime, including aborts.
	*img = guidedFinalizerImage{}
	return nil
}

func TestFinalizerRefine(t *testing.T) {
	file, pin := confGenerate(t, conformance.LoadFinalizer(t, "../.."))
	suite, plan := confPlan(t, file, pin, "snapshot-reconciler-v1")
	plan.PlanBuild = "restart-and-protect-v1"
	plan.Commands = []string{"restart", "protect", "authorize", "queue-apply"}
	expand := plan.Expand
	plan.Expand = func(row int, cmd string) (replay.Expansion, bool) {
		state := suite.Rows[row].State
		switch cmd {
		case "protect":
			if state["owner"] != "Bare" {
				return replay.Expansion{}, false
			}
		case "authorize":
			if state["owner"] != "Protected" || state["receipt"] != "Absent" {
				return replay.Expansion{}, false
			}
		case "queue-apply":
			if state["receipt"] != "Granted" || state["queued"] != "false" {
				return replay.Expansion{}, false
			}
		}
		return expand(row, cmd)
	}
	a := &savedFinalizer{&confAdapter{t: t}}
	opts := replay.RefineOptions{HistoryOptions: replay.HistoryOptions{MaxPrefix: 3, MaxSuffix: 2, MaxRuns: 256, MaxContrasts: 3}, MaxSnapshots: 32, MaxConcretePerRow: 8}
	r, err := replay.Refine(t.Context(), suite, plan, a, opts)
	if err != nil || r.Outcome != replay.Inconclusive || r.RunBound || r.Pairs == 0 || r.Saves == 0 || r.Saves != r.Releases || r.Restores == 0 || len(r.Contrasts) > 0 {
		t.Fatalf("unexpected bounded refinement: %+v %v", r, err)
	}
	t.Logf("%s: %d pairs; saves/restores/releases=%d/%d/%d", r.Outcome, r.Pairs, r.Saves, r.Restores, r.Releases)
}

func TestFinalizerSnapshotBoundaries(t *testing.T) {
	ctx := t.Context()
	var saves, resets, prefixCommands, matchedCuts, matchedSteps, drift int
	var fenced, pendingRestarts, unacked, rejected int
	prefix := func(commands []string) *confAdapter {
		t.Helper()
		a := &confAdapter{t: t}
		must(t, a.Reset(ctx))
		resets++
		for _, cmd := range commands {
			must(t, a.Apply(ctx, cmd))
			prefixCommands++
		}
		return a
	}
	read := func(a *confAdapter) confBoundary {
		t.Helper()
		b, err := a.Observe(ctx)
		must(t, err)
		return b
	}
	for _, tc := range []struct {
		scenario, cut string
		want          confProjection
		branch        []string
	}{
		{"queued", "queue-apply", confProjection{owner: "Protected", receipt: "Granted", database: true, valid: true, held: true, queued: true},
			[]string{"restart", "delete", "lost-close", "restart", "late-delivery", "release"}},
		{"queued", "release", confProjection{owner: "Released", receipt: "Closed", database: true, valid: true, queued: true},
			[]string{"restart", "late-delivery", "replace", "stale-uid"}},
		{"async", "async-close", confProjection{owner: "Deleting", receipt: "Closing", database: true, valid: true, held: true},
			[]string{"restart", "closing", "finish", "restart", "release"}},
	} {
		path := confScenarios[tc.scenario]
		cut := slices.Index(path, tc.cut) + 1
		if cut == 0 || cut == len(path) {
			t.Fatalf("missing cut or suffix: %s/%s", tc.scenario, tc.cut)
		}
		a := prefix(path[:cut])
		if got := read(a); got.state != tc.want {
			t.Fatalf("%s: unexpected save boundary %+v", tc.cut, got)
		}
		image := guidedFinalizerSave(a)
		saves++
		for branch, suffix := range [][]string{path[cut:], tc.branch} {
			fresh := prefix(path[:cut])
			if tc.cut == "release" && branch == 0 {
				// Omit the durable fence, keeping the in-flight grant. Reject
				// this restore before delivery; it is not a product failure.
				broken := image
				broken.dir = t.TempDir()
				broken.restore()
				want, got := read(fresh), read(a)
				d := confCompare(tc.cut, want, got)
				if d.Kind != "projection" || want.state.receipt != "Closed" || got.state.receipt != "Absent" || !got.state.queued {
					t.Fatalf("missing fence not isolated: %+v, fresh %+v, restored %+v", d, want, got)
				}
				drift++
			}
			image.restore()
			compare := func(cmd string) confBoundary {
				t.Helper()
				want, got := read(fresh), read(a)
				if d := confCompare(cmd, want, got); d != (conformance.Difference{}) {
					t.Fatalf("SNAPSHOT_DRIFT %s/%d/%s: %+v, fresh %+v, restored %+v", tc.cut, branch, cmd, d, want, got)
				}
				return got
			}
			before := compare(tc.cut).state
			matchedCuts++
			for _, cmd := range suffix {
				must(t, fresh.Apply(ctx, cmd))
				must(t, a.Apply(ctx, cmd))
				b := compare(cmd)
				matchedSteps++
				switch cmd {
				case "restart":
					if b.state != before {
						t.Fatalf("restart changed %+v to %+v", before, b.state)
					}
					if b.state.receipt == "Closing" {
						pendingRestarts++
					}
				case "lost-close":
					closeCall := confCall{op: "Close", target: confKey(confGrant.Key), delivered: true, committed: true}
					if b.result != "lost" || !slices.Contains(b.calls, closeCall) || !b.state.held || b.state.receipt != "Closed" {
						t.Fatalf("missing unacknowledged Close: %+v", b)
					}
					unacked++
				case "late-delivery":
					// Apply("late-delivery") also requires workflow.ErrClosed.
					if !before.queued || before.receipt != "Closed" || b.state.queued || b.state.binding || b.state.receipt != "Closed" {
						t.Fatalf("late delivery escaped fence: %+v -> %+v", before, b)
					}
					fenced++
				case "stale-uid":
					if b.result != "rejected" || !b.state.held || b.state.owner != "Replacement" {
						t.Fatalf("cached release affected replacement: %+v", b)
					}
					rejected++
				}
				before = b.state
			}
			if before.receipt != "Closed" || before.binding || before.queued || (before.owner != "Released" && before.owner != "Replacement") {
				t.Fatalf("%s/%d: incomplete suffix %+v", tc.cut, branch, before)
			}
		}
	}
	if fenced == 0 || pendingRestarts == 0 || unacked == 0 || rejected == 0 || drift != 1 {
		t.Fatalf("missing controls: fenced=%d pending restarts=%d lost Close=%d stale UID=%d drift=%d", fenced, pendingRestarts, unacked, rejected, drift)
	}
	t.Logf("TESTED saves=%d resets=%d prefix commands=%d matched restores=%d matched suffix pairs=%d fenced=%d pending restarts=%d lost Close=%d stale UID=%d rejected SNAPSHOT_DRIFT=%d",
		saves, resets, prefixCommands, matchedCuts, matchedSteps, fenced, pendingRestarts, unacked, rejected, drift)
}
