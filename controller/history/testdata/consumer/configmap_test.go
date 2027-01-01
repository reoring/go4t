package consumer_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	op "example.org/consumer/configmap/operator"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func delivery(key client.ObjectKey, events, value string) *unstructured.Unstructured {
	obj := op.Object()
	obj.SetNamespace(key.Namespace)
	obj.SetName(key.Name)
	obj.Object["spec"] = map[string]any{"events": events, "value": value}
	return obj
}

func checkDelivery(t *testing.T, parent *unstructured.Unstructured, cm *corev1.ConfigMap, want string) {
	t.Helper()
	ref := metav1.GetControllerOfNoCopy(cm)
	if ref == nil || ref.APIVersion != "machines.go4t.dev/v1" || ref.Kind != "ConfigDelivery" || ref.Name != parent.GetName() || ref.UID != parent.GetUID() {
		t.Fatalf("controller = %+v, want ConfigDelivery %s (UID %s)", ref, parent.GetName(), parent.GetUID())
	}
	if got, ok := cm.Data["message"]; !ok || got != want {
		t.Fatalf("ConfigMap data = %q, want message=%q", cm.Data, want)
	}
}

func testConfigAdmission(t *testing.T, c client.Client) {
	ctx := t.Context()
	key := client.ObjectKey{Namespace: "default", Name: "admission"}
	for _, spec := range []map[string]any{
		{"events": "T"}, {"value": "ok"}, {"events": "T", "value": true},
		{"events": "TAR", "value": "ok"}, {"events": strings.Repeat("R", 65), "value": "ok"},
	} {
		obj := delivery(key, "", "")
		obj.Object["spec"] = spec
		if err := c.Create(ctx, obj, client.DryRunAll); !apierrors.IsInvalid(err) {
			t.Fatalf("create with spec %v: got %v, want Invalid", spec, err)
		}
	}
	must(t, c.Create(ctx, delivery(key, strings.Repeat("TR", 32), ""), client.DryRunAll))
	obj := delivery(key, "TR", "ok")
	must(t, c.Create(ctx, obj))
	for _, history := range []string{"T", "RR", "TTR"} {
		bad := obj.DeepCopy()
		must(t, unstructured.SetNestedField(bad.Object, history, "spec", "events"))
		if err := c.Update(ctx, bad); !apierrors.IsInvalid(err) {
			t.Fatalf("rewrite TR to %q: got %v, want Invalid", history, err)
		}
	}
	must(t, c.Delete(ctx, obj))
}

func testConfigReconcile(t *testing.T, c client.WithWatch, requests *traffic) {
	ctx := t.Context()
	key := client.ObjectKey{Namespace: "default", Name: "delivery"}
	pass := func(cl client.Client, want ...string) error {
		t.Helper()
		requests.writes = requests.writes[:0]
		result, err := (&op.Reconciler{Client: cl}).Reconcile(ctx, ctrl.Request{NamespacedName: key})
		if !slices.Equal(requests.writes, want) || (err == nil && !result.IsZero()) {
			t.Fatalf("writes=%v, want %v; result=%+v, err=%v", requests.writes, want, result, err)
		}
		return err
	}
	read := func() *corev1.ConfigMap {
		t.Helper()
		cm := &corev1.ConfigMap{}
		must(t, c.Get(ctx, key, cm))
		return cm
	}
	parent := delivery(key, "", "initial")
	must(t, c.Create(ctx, parent))
	must(t, pass(c))
	if err := c.Get(ctx, key, &corev1.ConfigMap{}); !apierrors.IsNotFound(err) {
		t.Fatalf("paused without a child: got %v, want NotFound", err)
	}
	must(t, unstructured.SetNestedField(parent.Object, "T", "spec", "events"))
	must(t, c.Update(ctx, parent))
	unavailable := errors.New("read unavailable")
	for _, failChild := range []bool{false, true} {
		broken := interceptor.NewClient(c, interceptor.Funcs{Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, dst client.Object, opts ...client.GetOption) error {
			if _, child := dst.(*corev1.ConfigMap); child == failChild {
				return unavailable
			}
			return cl.Get(ctx, key, dst, opts...)
		}})
		if err := pass(broken); !errors.Is(err, unavailable) {
			t.Fatalf("failed read (child=%v): %v", failChild, err)
		}
	}

	// The API accepts the create, but the caller never receives its reply.
	lost := errors.New("create reply lost")
	uncertain := interceptor.NewClient(c, interceptor.Funcs{Create: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
		if err := cl.Create(ctx, obj, opts...); err != nil {
			return err
		}
		return lost
	}})
	if err := pass(uncertain, http.MethodPost); !errors.Is(err, lost) {
		t.Fatalf("lost create reply: %v", err)
	}
	cm := read()
	checkDelivery(t, parent, cm, "initial")
	must(t, pass(c)) // A new reconciler observes the accepted child.

	// Admission rejects these inputs. Interpose a malformed observation on
	// the parent read only; it must fail before even looking up the child.
	for _, spec := range []map[string]any{
		{"events": "TX", "value": "bad"}, {"value": "bad"},
		{"events": "T"}, {"events": "T", "value": true},
	} {
		malformed := interceptor.NewClient(c, interceptor.Funcs{Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, dst client.Object, opts ...client.GetOption) error {
			obj, ok := dst.(*unstructured.Unstructured)
			if !ok {
				t.Fatalf("read %T after invalid projection of %v", dst, spec)
			}
			must(t, cl.Get(ctx, key, obj, opts...))
			obj.Object["spec"] = spec
			return nil
		}})
		if err := pass(malformed); err == nil || read().ResourceVersion != cm.ResourceVersion {
			t.Fatalf("invalid spec %v: got %v, want error and unchanged child", spec, err)
		}
	}

	cm.Data["message"] = "drift"
	cm.Data["other"] = "before"
	must(t, c.Update(ctx, cm))
	stale := cm.DeepCopy()
	cm.Data["other"] = "after"
	cm.Labels = map[string]string{"source": "user"}
	must(t, c.Update(ctx, cm))
	// Only the child read lags. The server checks the real patch preconditions.
	lag := interceptor.NewClient(c, interceptor.Funcs{Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, dst client.Object, opts ...client.GetOption) error {
		if child, ok := dst.(*corev1.ConfigMap); ok {
			stale.DeepCopyInto(child)
			return nil
		}
		return cl.Get(ctx, key, dst, opts...)
	}})
	if err := pass(lag, http.MethodPatch); !apierrors.IsConflict(err) || read().ResourceVersion != cm.ResourceVersion {
		t.Fatalf("stale child patch did not preserve the concurrent write: %v", err)
	}
	must(t, pass(c, http.MethodPatch))
	fixed := read()
	checkDelivery(t, parent, fixed, "initial")
	if fixed.UID != cm.UID || fixed.Data["other"] != "after" || fixed.Labels["source"] != "user" {
		t.Fatal("repair replaced the child or lost unrelated fields")
	}
	for range 3 {
		must(t, pass(c))
	}
	t.Log("lost create reply recovered; stale patch rejected; 3 stable passes, 0 writes")

	parent.Object["spec"] = map[string]any{"events": "TRT", "value": "paused"}
	must(t, c.Update(ctx, parent))
	must(t, pass(c))
	if read().ResourceVersion != fixed.ResourceVersion {
		t.Fatal("pause changed the existing child")
	}
	// envtest has no garbage collector. A replacement must not take over
	// the child of a deleted ConfigDelivery, even at the same name.
	must(t, c.Delete(ctx, parent))
	must(t, pass(c)) // Missing primary, not a read failure.
	replacement := delivery(key, "T", "replacement")
	must(t, c.Create(ctx, replacement))
	if replacement.GetUID() == parent.GetUID() {
		t.Fatal("expected a new parent UID")
	}
	must(t, pass(c))
	if read().ResourceVersion != fixed.ResourceVersion {
		t.Fatal("replacement adopted or changed the previous UID's child")
	}
	fixed.OwnerReferences = nil
	must(t, c.Update(ctx, fixed))
	must(t, pass(c))
	if read().ResourceVersion != fixed.ResourceVersion {
		t.Fatal("adopted or changed an unowned ConfigMap")
	}
}

func testConfigManager(t *testing.T, cfg *rest.Config, c client.Client) {
	ctx := t.Context()
	key := client.ObjectKey{Namespace: "default", Name: "cold"}
	parent := delivery(key, "", "ready")
	must(t, c.Create(ctx, parent))
	// No child or running controller. Replaying just the final R would pause.
	for _, history := range []string{"T", "TR"} {
		must(t, unstructured.SetNestedField(parent.Object, history, "spec", "events"))
		must(t, c.Update(ctx, parent))
	}
	startManager(t, cfg, func(mgr ctrl.Manager) error {
		return (&op.Reconciler{Client: mgr.GetClient()}).SetupWithManager(mgr)
	})
	await := func() *corev1.ConfigMap {
		t.Helper()
		var cm *corev1.ConfigMap
		must(t, wait.PollUntilContextTimeout(ctx, 25*time.Millisecond, 10*time.Second, true, func(ctx context.Context) (bool, error) {
			cm = &corev1.ConfigMap{}
			if err := c.Get(ctx, key, cm); err != nil {
				return false, client.IgnoreNotFound(err)
			}
			return cm.Data["message"] == "ready", nil
		}))
		checkDelivery(t, parent, cm, "ready")
		return cm
	}
	cm := await()
	cm.Data["message"] = "external"
	cm.Data["other"] = "preserve"
	must(t, c.Update(ctx, cm)) // Child event only; no manual Reconcile.
	fixed := await()
	if fixed.UID != cm.UID || fixed.Data["other"] != "preserve" {
		t.Fatal("watch-driven repair lost child identity or unrelated data")
	}
	current := op.Object()
	must(t, c.Get(ctx, key, current))
	if _, status := current.Object["status"]; status || current.GetResourceVersion() != parent.GetResourceVersion() {
		t.Fatal("ConfigDelivery manager wrote to the primary")
	}
	t.Log("cold manager replayed TR and repaired child-only drift")
}
