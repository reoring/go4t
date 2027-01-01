package history

import (
	"context"
	"io"
	"reflect"
	"strings"
	"testing"

	owned "github.com/reoring/go4t/controller/ownedconfigmap"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func trace(events string) (string, error) {
	return Replay(events, "S", map[byte]byte{'X': 'a', 'Y': 'b'}, func(s string, e byte) string { return s + string(e) })
}

func TestReplay(t *testing.T) {
	for events, want := range map[string]string{"": "S", "YX": "Sba", strings.Repeat("XY", 32): "S" + strings.Repeat("ab", 32)} {
		if got, err := trace(events); err != nil || got != want {
			t.Errorf("trace(%q) = %q, %v; want %q", events, got, err, want)
		}
	}
}

func newNotice() *unstructured.Unstructured {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(schema.GroupVersionKind{Group: "machines.go4t.dev", Version: "v1", Kind: "Notice"})
	return obj
}

var request = ctrl.Request{NamespacedName: client.ObjectKey{Namespace: "team", Name: "notice"}}

func notice() *unstructured.Unstructured {
	obj := newNotice()
	obj.SetNamespace(request.Namespace)
	obj.SetName(request.Name)
	obj.SetUID("parent")
	obj.SetResourceVersion("15")
	obj.Object["spec"] = map[string]any{"events": "XY", "value": ""}
	return obj
}

// Inject the read directly: a client storing the object can add a missing
// resourceVersion or refuse to serve a different identity at this key.
func requireRejection(t *testing.T, obj *unstructured.Unstructured, child bool, want string) {
	t.Helper()
	b := Binding{New: newNotice, Phase: trace}
	if child {
		b.Child = &ConfigMap{When: "Sab", Key: "message", Decide: func(bool, owned.Child) owned.Action {
			t.Fatal("invalid projection reached the child policy")
			return owned.Noop
		}}
	}
	reads, writes := 0, 0
	c := fake.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
		Get: func(_ context.Context, _ client.WithWatch, _ client.ObjectKey, dst client.Object, _ ...client.GetOption) error {
			reads++
			primary, ok := dst.(*unstructured.Unstructured)
			if !ok {
				t.Fatalf("invalid projection caused a read of %T", dst)
			}
			obj.DeepCopyInto(primary)
			return nil
		},
		Create: func(context.Context, client.WithWatch, client.Object, ...client.CreateOption) error {
			writes++
			return io.ErrUnexpectedEOF
		},
		Patch: func(context.Context, client.WithWatch, client.Object, client.Patch, ...client.PatchOption) error {
			writes++
			return io.ErrUnexpectedEOF
		},
		SubResourceUpdate: func(context.Context, client.Client, string, client.Object, ...client.SubResourceUpdateOption) error {
			writes++
			return io.ErrUnexpectedEOF
		},
	}).Build()
	result, err := b.Reconcile(t.Context(), c, request)
	if err == nil || !strings.Contains(err.Error(), want) || !result.IsZero() || reads != 1 || writes != 0 {
		t.Fatalf("child=%t result=%+v err=%v want %q reads=%d writes=%d", child, result, err, want, reads, writes)
	}
}

func TestInvalidPrimaryStopsBothSinks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*unstructured.Unstructured)
		want   string
	}{
		{"wrong namespace", func(o *unstructured.Unstructured) { o.SetNamespace("other") }, "primary"},
		{"wrong name", func(o *unstructured.Unstructured) { o.SetName("other") }, "primary"},
		{"wrong kind", func(o *unstructured.Unstructured) { o.SetKind("Other") }, "primary"},
		{"missing UID", func(o *unstructured.Unstructured) { o.SetUID("") }, "primary"},
		{"missing resourceVersion", func(o *unstructured.Unstructured) { o.SetResourceVersion("") }, "resourceVersion"},
		{"missing events", func(o *unstructured.Unstructured) { unstructured.RemoveNestedField(o.Object, "spec", "events") }, "spec.events"},
		{"malformed events", func(o *unstructured.Unstructured) { o.Object["spec"].(map[string]any)["events"] = true }, "spec.events"},
		{"unknown code", func(o *unstructured.Unstructured) { o.Object["spec"].(map[string]any)["events"] = "XYQ" }, "unknown event"},
		{"too long", func(o *unstructured.Unstructured) {
			o.Object["spec"].(map[string]any)["events"] = strings.Repeat("X", 65)
		}, "64"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obj := notice()
			tc.change(obj)
			requireRejection(t, obj, false, tc.want)
			requireRejection(t, obj, true, tc.want)
		})
	}
}

func TestConfigMapRequiresStringValueEvenWhenPaused(t *testing.T) {
	for _, events := range []string{"", "XY"} {
		obj := notice()
		spec := map[string]any{"events": events}
		obj.Object["spec"] = spec
		requireRejection(t, obj, true, "spec.value")
		spec["value"] = false
		requireRejection(t, obj, true, "spec.value")
		spec["value"] = ""
		b := Binding{Phase: trace, Child: &ConfigMap{When: "Sab"}}
		enabled, value, err := b.projectConfigMap(obj)
		if err != nil || value != "" || enabled != (events == "XY") {
			t.Fatalf("events=%q enabled=%t value=%q err=%v", events, enabled, value, err)
		}
	}
}

func TestStatusOnlyChangesPhase(t *testing.T) {
	obj := notice()
	obj.Object["status"] = map[string]any{"phase": true, "other": "keep"}
	requireRejection(t, obj, false, "phase")
	obj.Object["status"] = map[string]any{"phase": "old", "other": "keep"}
	want := obj.DeepCopy()
	want.Object["status"].(map[string]any)["phase"] = "Sab"
	updates := 0
	c := fake.NewClientBuilder().WithStatusSubresource(newNotice()).WithObjects(obj).WithInterceptorFuncs(interceptor.Funcs{
		SubResourceUpdate: func(ctx context.Context, c client.Client, sub string, updated client.Object, opts ...client.SubResourceUpdateOption) error {
			updates++
			if sub != "status" || !reflect.DeepEqual(updated, want) {
				t.Fatalf("unexpected %s update: %+v, want %+v", sub, updated, want)
			}
			return c.SubResource(sub).Update(ctx, updated, opts...)
		},
	}).Build()
	b := Binding{New: newNotice, Phase: trace}
	for range 2 {
		if result, err := b.Reconcile(t.Context(), c, request); err != nil || !result.IsZero() {
			t.Fatalf("result=%+v err=%v", result, err)
		}
	}
	if updates != 1 {
		t.Fatalf("status updates = %d, want one followed by a stable pass", updates)
	}
}
