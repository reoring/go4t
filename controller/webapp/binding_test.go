package webapp

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/reoring/go4t/controller/example/api"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func lifecycleApp() *api.WebApplication {
	return &api.WebApplication{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: "app", UID: "owner", Generation: 3, ResourceVersion: "15"},
		Spec: api.WebApplicationSpec{
			DatabaseRef: api.Reference{Name: "db", UID: "db-1"}, SecretRef: api.Reference{Name: "credentials", UID: "secret-1"},
			Image: "example.org/app:v1", Replicas: 1, Port: 8080,
		},
	}
}

func lifecycleDatabase() *api.Database {
	return &api.Database{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: "db", UID: "db-1", Generation: 4},
		Status:     api.Status{Conditions: []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, ObservedGeneration: 4}}},
	}
}

func lifecycleBinding(decide func(Facts) Decision) Binding[*api.WebApplication, *api.Database] {
	return Binding[*api.WebApplication, *api.Database]{
		NewPrimary:  func() *api.WebApplication { return &api.WebApplication{} },
		NewDatabase: func() *api.Database { return &api.Database{} },
		Project: func(p *api.WebApplication) Spec {
			s := p.Spec
			return Spec{Suspended: s.Suspended, Database: Reference(s.DatabaseRef), Secret: Reference(s.SecretRef),
				Image: s.Image, Config: s.Config, Replicas: s.Replicas, Port: s.Port}
		},
		Conditions:         func(p *api.WebApplication) *[]metav1.Condition { return &p.Status.Conditions },
		DatabaseConditions: func(d *api.Database) []metav1.Condition { return d.Status.Conditions },
		Decide:             decide,
	}
}

func lifecycleClient(t *testing.T, objects ...client.Object) *fake.ClientBuilder {
	t.Helper()
	s := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{api.AddToScheme, corev1.AddToScheme, appsv1.AddToScheme} {
		if err := add(s); err != nil {
			t.Fatal(err)
		}
	}
	return fake.NewClientBuilder().WithScheme(s).WithStatusSubresource(&api.WebApplication{}).WithObjects(objects...)
}

func TestBindingDeletionBeforeProjection(t *testing.T) {
	app := lifecycleApp()
	app.DeletionTimestamp, app.Finalizers = new(metav1.Now()), []string{"example.org/hold"}
	app.Spec = api.WebApplicationSpec{Suspended: true}
	b := lifecycleBinding(func(f Facts) Decision {
		if f != (Facts{Deleting: true}) {
			t.Fatalf("deleting snapshot: %+v", f)
		}
		return Decision{Action: Noop}
	})
	b.Project = func(*api.WebApplication) Spec { t.Fatal("projected a deleting object"); return Spec{} }
	c := lifecycleClient(t, app).Build()
	for _, name := range []string{app.Name, "absent"} {
		result, err := b.Reconcile(t.Context(), c, ctrl.Request{NamespacedName: client.ObjectKey{Namespace: app.Namespace, Name: name}})
		if err != nil || !result.IsZero() {
			t.Fatalf("%s: result=%+v err=%v", name, result, err)
		}
	}
}

func TestWorkloadInputs(t *testing.T) {
	app := lifecycleApp()
	valid := lifecycleBinding(nil).Project(app)
	valid.Port = 65535
	if !validInputs(app, valid) {
		t.Fatal("valid port and empty config rejected")
	}
	for _, tc := range []struct {
		name   string
		change func(*Spec)
	}{
		{"missing database", func(s *Spec) { s.Database.Name = "" }},
		{"unpinned database", func(s *Spec) { s.Database.UID = "" }},
		{"cross namespace", func(s *Spec) { s.Secret.Name = "other/key" }},
		{"unpinned secret", func(s *Spec) { s.Secret.UID = "" }},
		{"empty image", func(s *Spec) { s.Image = "" }},
		{"zero replicas", func(s *Spec) { s.Replicas = 0 }},
		{"zero port", func(s *Spec) { s.Port = 0 }},
		{"port overflow", func(s *Spec) { s.Port = 65536 }},
	} {
		input := valid
		tc.change(&input)
		if validInputs(app, input) {
			t.Errorf("accepted %s", tc.name)
		}
	}
}

func TestBindingReadFailuresAndSingleMutation(t *testing.T) {
	ctx := t.Context()
	app := lifecycleApp()
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: app.Namespace, Name: app.Spec.SecretRef.Name, UID: app.Spec.SecretRef.UID}}
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(app)}
	// Two passes share no state in the binding. The second pass may create
	// a child only because it observes the first pass's non-ready condition.
	// The seventh read checks the serialized shape for first publication.
	for failAt := 0; failAt <= 7; failAt++ {
		reads, writes := 0, 0
		c := lifecycleClient(t, app, lifecycleDatabase(), secret).WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				reads++
				if key.Name == secret.Name {
					meta, ok := obj.(*metav1.PartialObjectMetadata)
					if !ok || meta.GroupVersionKind() != corev1.SchemeGroupVersion.WithKind("Secret") {
						t.Fatalf("not a metadata-only Secret read: %T", obj)
					}
				}
				if reads == failAt {
					return io.ErrClosedPipe
				}
				return c.Get(ctx, key, obj, opts...)
			},
			Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
				writes++
				return c.Create(ctx, obj, opts...)
			},
			SubResourcePatch: func(ctx context.Context, c client.Client, sub string, obj client.Object, patch client.Patch, opts ...client.SubResourcePatchOption) error {
				writes++
				return c.SubResource(sub).Patch(ctx, obj, patch, opts...)
			},
		}).Build()
		b := lifecycleBinding(func(f Facts) Decision {
			switch {
			case f.Database == Unread:
				return Decision{Action: ReadDatabase}
			case f.Secret == Unread:
				return Decision{Action: ReadSecret}
			case f.ConfigMap == Unseen:
				return Decision{Action: ReadChildren}
			}
			if f.ConfigMap != Absent || f.Deployment != Absent || f.Service != Absent {
				t.Fatalf("incomplete children: %+v", f)
			}
			d := Decision{Action: SyncConfigMap, Status: metav1.ConditionFalse, Reason: "Progressing"}
			if f.StatusChanged {
				d.Action = Publish
			}
			return d
		})
		result, err := b.Reconcile(ctx, c, req)
		if failAt > 0 {
			if !errors.Is(err, io.ErrClosedPipe) || !result.IsZero() || reads != failAt || writes != 0 {
				t.Fatalf("read %d: result=%+v err=%v reads=%d writes=%d", failAt, result, err, reads, writes)
			}
			continue
		}
		if err != nil || result.RequeueAfter <= 0 || reads != 7 || writes != 1 {
			t.Fatalf("publish: result=%+v err=%v reads=%d writes=%d", result, err, reads, writes)
		}
		result, err = b.Reconcile(ctx, c, req)
		if err != nil || !result.IsZero() || reads != 13 || writes != 2 {
			t.Fatalf("create: result=%+v err=%v reads=%d writes=%d", result, err, reads, writes)
		}
		cm := &corev1.ConfigMap{}
		if err := c.Get(ctx, req.NamespacedName, cm); err != nil {
			t.Fatal(err)
		}
		if owner := metav1.GetControllerOf(cm); owner == nil || owner.UID != app.UID || owner.Kind != "WebApplication" {
			t.Fatalf("child created for the wrong primary: %+v", owner)
		}
	}
}
