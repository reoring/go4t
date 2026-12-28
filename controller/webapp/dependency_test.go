package webapp

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/reoring/go4t/controller/example/api"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestDatabaseGate(t *testing.T) {
	b := lifecycleBinding(nil)
	ref := b.Project(lifecycleApp()).Database
	for _, tc := range []struct {
		name   string
		change func(*api.Database)
		want   Dependency
	}{
		{"current", nil, Ready},
		{"absent", func(d *api.Database) { d.Namespace = "other" }, Missing},
		{"replacement", func(d *api.Database) { d.UID = "db-2" }, Replaced},
		{"deleting", func(d *api.Database) {
			d.DeletionTimestamp, d.Finalizers = new(metav1.Now()), []string{"example.org/hold"}
		}, Pending},
		{"stale", func(d *api.Database) { d.Generation++ }, Pending},
		{"unknown", func(d *api.Database) { d.Status.Conditions[0].Status = metav1.ConditionUnknown }, Pending},
		{"missing condition", func(d *api.Database) { d.Status.Conditions = nil }, Pending},
	} {
		db := lifecycleDatabase()
		if tc.change != nil {
			tc.change(db)
		}
		c := lifecycleClient(t, db).Build()
		got, err := observeDependency(t.Context(), c, "team", ref, b.NewDatabase(), b.DatabaseConditions)
		if err != nil || got != tc.want {
			t.Errorf("%s: got %d, %v; want %d", tc.name, got, err, tc.want)
		}
	}
}

func TestSecretGateRequiresExplicitRebinding(t *testing.T) {
	app := lifecycleApp()
	ref := Reference(app.Spec.SecretRef)
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: app.Namespace, Name: ref.Name, UID: "replacement"}}
	c := lifecycleClient(t, secret).Build()
	for _, want := range []Dependency{Replaced, Ready} {
		got, err := observeDependency(t.Context(), c, app.Namespace, ref, secretMetadata(), nil)
		if err != nil || got != want {
			t.Fatalf("pin %s: got %d, %v; want %d", ref.UID, got, err, want)
		}
		ref.UID = secret.UID
	}
}

func TestSecretReadErrorAfterMissingDatabase(t *testing.T) {
	app := lifecycleApp()
	c := lifecycleClient(t, app).WithInterceptorFuncs(interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if key.Name == app.Spec.SecretRef.Name {
				return io.ErrUnexpectedEOF
			}
			return c.Get(ctx, key, obj, opts...)
		},
	}).Build()
	b := lifecycleBinding(func(f Facts) Decision {
		switch f.Database {
		case Unread:
			return Decision{Action: ReadDatabase}
		case Missing:
			if f.Secret != Unread {
				t.Fatalf("classified a failed Secret read: %+v", f)
			}
			return Decision{Action: ReadSecret}
		default:
			t.Fatalf("missing Database classified as %d", f.Database)
			return Decision{}
		}
	})
	result, err := b.Reconcile(t.Context(), c, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(app)})
	if !errors.Is(err, io.ErrUnexpectedEOF) || !result.IsZero() {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}
