package finalizer_test

import (
	"context"
	"slices"
	"testing"

	"github.com/reoring/go4t/controller/finalizer"
	"github.com/reoring/go4t/controller/workflow"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// A lagging informer can retain an old object while writes reach the new one.
type cached struct {
	client.Client
	cache client.Reader
}

func (c cached) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	return c.cache.Get(ctx, key, obj, opts...)
}

func TestStaleReceiptCannotReleaseAnotherVersion(t *testing.T) {
	p := request()
	p.Finalizers = []string{finalizer.Name, sibling}
	c := fake.NewClientBuilder().WithObjects(p).Build()
	must(t, c.Delete(t.Context(), p))
	testReleaseCAS(t, c)
}

// Run this on both the fake and the API server. A real replacement normally
// changes both tokens. Hold one constant to catch a missing test for the other.
func testReleaseCAS(t *testing.T, c client.Client) {
	ctx := t.Context()
	s := open(t, t.TempDir())
	old := stored(t, c, finalizer.Name, sibling)
	fresh := old.DeepCopy()
	fresh.Annotations["race"] = "keep"
	must(t, c.Update(ctx, fresh))
	replaced := fresh.DeepCopy()
	replaced.UID = "previous-owner"
	if finalizer.Key(fresh.UID).Target == finalizer.Key(replaced.UID).Target {
		t.Fatal("replacement reused the previous external target")
	}
	for _, stale := range []*corev1.ConfigMap{replaced, old} {
		must(t, s.Close(ctx, finalizer.Key(stale.UID)))
		cache := fake.NewClientBuilder().WithObjects(stale).Build()
		w := &wire{Provider: s}
		r := controller(patchRecorder{cached{c, cache}, w}, w)
		result, err := r.Reconcile(ctx, req)
		if err == nil || !result.IsZero() || !slices.Equal(w.calls, []string{"observe", "patch"}) {
			t.Fatalf("stale snapshot %s/%s: %v, %+v, %v", stale.UID, stale.ResourceVersion, w.calls, result, err)
		}
		if got := stored(t, c, finalizer.Name, sibling); got.UID != fresh.UID || got.ResourceVersion != fresh.ResourceVersion {
			t.Fatal("stale release changed the current object")
		}
	}
	w := &wire{Provider: s}
	w.pass(t, c, false, nil, "observe", "patch")
	if stored(t, c, sibling).Annotations["race"] != "keep" {
		t.Fatal("release overwrote another writer")
	}
}

type crossedGrant struct {
	workflow.Provider
	other workflow.Key
}

func (p crossedGrant) Current(ctx context.Context, _ workflow.Key) (workflow.Grant, error) {
	return p.Provider.Current(ctx, p.other)
}

func TestGrantBoundToBothOwnerAndTarget(t *testing.T) {
	ctx := t.Context()
	p := request()
	p.Finalizers = []string{finalizer.Name}
	c := fake.NewClientBuilder().WithObjects(p, database()).Build()
	s := open(t, t.TempDir())
	g := authorize(t, s, p)
	for _, other := range []workflow.Key{{Owner: "other", Target: g.Key.Target}, {Owner: g.Key.Owner, Target: "other"}} {
		foreign := g
		foreign.Key = other
		must(t, s.Authorize(ctx, foreign))
		w := &wire{Provider: crossedGrant{s, other}}
		result, err := controller(patchRecorder{c, w}, w).Reconcile(ctx, req)
		if err == nil || !result.IsZero() || !slices.Equal(w.calls, []string{"observe", "current"}) {
			t.Fatalf("misdirected grant: %v, %+v, %v", w.calls, result, err)
		}
	}
}

// Model a provider whose Close is still in progress. Its eventual completion
// is not a Kubernetes event: only the timer can wake this deleting primary.
type closing struct{ workflow.Provider }

func (p closing) Observe(context.Context, workflow.Key) (workflow.State, error) {
	return workflow.Closing, nil
}

func TestCloseInProgressPollsWithoutResubmitting(t *testing.T) {
	ctx := t.Context()
	p := request()
	p.Finalizers = []string{finalizer.Name, sibling}
	c := fake.NewClientBuilder().WithObjects(p).Build()
	must(t, c.Delete(ctx, p))
	s := open(t, t.TempDir())
	w := &wire{Provider: closing{s}}
	w.pass(t, c, true, nil, "observe")
	stored(t, c, finalizer.Name, sibling)
	must(t, s.Close(ctx, finalizer.Key(p.UID)))
	w.Provider = s
	w.pass(t, c, false, nil, "observe", "patch")
	stored(t, c, sibling)
}
