package observe

import (
	"context"
	"testing"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func config(name string) *v1.ConfigMap {
	return &v1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "example", Name: name, UID: "stable", ResourceVersion: "1"}}
}

func TestDeleteIdentity(t *testing.T) {
	obj := config("empty")
	var observed *metav1.Preconditions
	cl := fake.NewClientBuilder().WithObjects(obj).WithInterceptorFuncs(interceptor.Funcs{
		Delete: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.DeleteOption) error {
			observed = (&client.DeleteOptions{}).ApplyOptions(opts).Preconditions
			return c.Delete(ctx, o, opts...)
		},
	}).Build()
	if err := retire(context.Background(), cl, obj); err != nil {
		t.Fatal(err)
	}
	if observed == nil || observed.UID == nil || *observed.UID != obj.UID ||
		observed.ResourceVersion == nil || *observed.ResourceVersion != obj.ResourceVersion {
		t.Fatalf("incorrect delete preconditions")
	}
}

type harness struct{ client client.WithWatch }

func newHarness(t *testing.T, objects ...client.Object) harness {
	t.Helper()
	hooks := interceptor.Funcs{}
	cl := fake.NewClientBuilder().WithObjects(objects...).WithInterceptorFuncs(hooks).Build()
	return harness{cl}
}

type request struct{ paused bool }

func TestPause(t *testing.T) {
	ctx := context.Background()
	target, peer := config("document"), config("settings")
	peer.UID = "peer"
	target.Data = map[string]string{"state": "current"}
	h := newHarness(t, target, peer)
	key := client.ObjectKeyFromObject(target)
	live := request{}
	if err := reconcile(ctx, h.client, live.paused, key); err != nil {
		t.Fatal(err)
	}
	live.paused = true
	if err := reconcile(ctx, h.client, live.paused, key); err != nil {
		t.Fatal(err)
	}
	if err := h.client.Get(ctx, key, &v1.ConfigMap{}); !errors.IsNotFound(err) {
		t.Fatalf("expected removal: %v", err)
	}
}
