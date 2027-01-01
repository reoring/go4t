package consumer_test

import (
	"context"
	"strings"
	"testing"
	"time"

	op "example.org/consumer/publication/operator"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func testPublication(t *testing.T, cfg *rest.Config, c client.WithWatch, requests *traffic) {
	ctx := t.Context()
	key := client.ObjectKey{Namespace: "default", Name: "document"}
	req := ctrl.Request{NamespacedName: key}
	read := func() *unstructured.Unstructured {
		obj := op.Object()
		must(t, c.Get(ctx, key, obj))
		return obj
	}
	set := func(obj *unstructured.Unstructured, events string) {
		must(t, unstructured.SetNestedField(obj.Object, events, "spec", "events"))
	}
	publication := func(events string) *unstructured.Unstructured {
		obj := op.Object()
		obj.SetNamespace(key.Namespace)
		obj.SetName(key.Name)
		set(obj, events)
		return obj
	}
	phase := func(obj *unstructured.Unstructured) string {
		value, _, err := unstructured.NestedString(obj.Object, "status", "phase")
		must(t, err)
		return value
	}
	reconcile := func(want string) {
		t.Helper()
		_, err := (&op.Reconciler{Client: c}).Reconcile(ctx, req)
		must(t, err)
		if got := phase(read()); got != want {
			t.Fatalf("status=%q want %q", got, want)
		}
	}
	for _, invalid := range []string{"AX", strings.Repeat("P", 65)} {
		if err := c.Create(ctx, publication(invalid), client.DryRunAll); !apierrors.IsInvalid(err) {
			t.Fatalf("invalid events admitted: %q: %v", invalid, err)
		}
	}
	must(t, c.Create(ctx, publication(strings.Repeat("P", 64)), client.DryRunAll))
	must(t, c.Create(ctx, publication("P")))
	reconcile("Waiting")
	obj := read()
	set(obj, "PA")
	must(t, c.Update(ctx, obj))
	stale := read()
	set(obj, "PAP")
	must(t, c.Update(ctx, obj))
	// Interpose a real previous read; the write goes to the real API server.
	lag := interceptor.NewClient(c, interceptor.Funcs{Get: func(_ context.Context, _ client.WithWatch, _ client.ObjectKey, dst client.Object, _ ...client.GetOption) error {
		stale.DeepCopyInto(dst.(*unstructured.Unstructured))
		return nil
	}})
	if _, err := (&op.Reconciler{Client: lag}).Reconcile(ctx, req); !apierrors.IsConflict(err) || phase(read()) != "Waiting" {
		t.Fatalf("stale status update was not rejected: %v", err)
	}
	reconcile("Live")
	live := read()
	requests.writes = requests.writes[:0]
	for range 3 {
		reconcile("Live")
	}
	if len(requests.writes) != 0 || live.GetResourceVersion() != read().GetResourceVersion() {
		t.Fatalf("stable projection rewrote status: %v", requests.writes)
	}
	set(live, "P")
	if err := c.Update(ctx, live); !apierrors.IsInvalid(err) {
		t.Fatalf("truncating the input history: %v", err)
	}
	must(t, c.Delete(ctx, live))
	must(t, c.Create(ctx, publication("P")))
	if read().GetUID() == live.GetUID() {
		t.Fatal("expected new UID")
	}
	reconcile("Waiting")
	t.Log("stale status rejected; fresh replay converged; 3 stable passes, 0 writes; truncation denied; replacement isolated")

	// Append twice with no controller running. A fresh manager sees only
	// the latest object and must reconstruct the missing intermediate state.
	obj = read()
	for _, trace := range []string{"PA", "PAP"} {
		set(obj, trace)
		must(t, c.Update(ctx, obj))
	}
	startManager(t, cfg, func(mgr ctrl.Manager) error {
		return (&op.Reconciler{Client: mgr.GetClient()}).SetupWithManager(mgr)
	})
	must(t, wait.PollUntilContextTimeout(ctx, 25*time.Millisecond, 10*time.Second, true, func(context.Context) (bool, error) {
		return phase(read()) == "Live", nil
	}))
	t.Log("cold manager reconstructed Live from PAP without observing PA")
}
