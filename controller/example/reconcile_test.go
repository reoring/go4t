package example_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/reoring/go4t/controller/example/api"
	"github.com/reoring/go4t/controller/example/message"
	"github.com/reoring/go4t/controller/example/other"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func scheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	must(t, corev1.AddToScheme(s))
	must(t, appsv1.AddToScheme(s))
	must(t, api.AddToScheme(s))
	return s
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newMessage(namespace, name string) *api.Message {
	return &api.Message{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       api.MessageSpec{Message: "hello\n世界"},
	}
}

func reconcileMessage(t *testing.T, c client.Client, m *api.Message) error {
	t.Helper()
	r := &message.Reconciler{Client: c}
	result, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(m)})
	if err == nil && !result.IsZero() {
		t.Fatalf("unexpected requeue: %+v", result)
	}
	return err
}

func childOf(t *testing.T, c client.Reader, parent client.Object, kind, key, value string) *corev1.ConfigMap {
	t.Helper()
	cm := &corev1.ConfigMap{}
	must(t, c.Get(t.Context(), client.ObjectKeyFromObject(parent), cm))
	ref := metav1.GetControllerOf(cm)
	if ref == nil || ref.APIVersion != api.GroupVersion.String() || ref.Kind != kind || ref.Name != parent.GetName() || ref.UID != parent.GetUID() {
		t.Fatalf("ConfigMap controller = %+v, want %s %s/%s (UID %s)", ref, kind, parent.GetNamespace(), parent.GetName(), parent.GetUID())
	}
	if got, ok := cm.Data[key]; !ok || got != value {
		t.Fatalf("ConfigMap data = %q, want %s=%q", cm.Data, key, value)
	}
	return cm
}

// Observe the generated controller's traffic separately from the test's own
// API operations. A frozen reader models an informer lagging behind the server.
type recorder struct {
	client.Client
	cache   client.Reader
	reads   atomic.Int32
	creates atomic.Int32
	patches atomic.Int32
	childRV atomic.Value
	webRV   atomic.Value
}

func (r *recorder) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	r.reads.Add(1)
	reader := r.cache
	if reader == nil {
		reader = r.Client
	}
	err := reader.Get(ctx, key, obj, opts...)
	if cm, ok := obj.(*corev1.ConfigMap); ok && err == nil {
		r.childRV.Store(cm.ResourceVersion)
	}
	if app, ok := obj.(*api.WebApplication); ok && err == nil {
		r.webRV.Store(app.ResourceVersion)
	}
	return err
}

func (r *recorder) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	r.creates.Add(1)
	return r.Client.Create(ctx, obj, opts...)
}

func (r *recorder) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	r.patches.Add(1)
	return r.Client.Patch(ctx, obj, patch, opts...)
}

func (r *recorder) Status() client.SubResourceWriter {
	return &statusRecorder{SubResourceWriter: r.Client.Status(), recorder: r}
}

type statusRecorder struct {
	client.SubResourceWriter
	recorder *recorder
}

func (w *statusRecorder) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.SubResourcePatchOption) error {
	w.recorder.patches.Add(1)
	return w.SubResourceWriter.Patch(ctx, obj, patch, opts...)
}

func (r *recorder) check(t *testing.T, reads, creates, patches int32) {
	t.Helper()
	if r.reads.Load() != reads || r.creates.Load() != creates || r.patches.Load() != patches {
		t.Fatalf("get/create/patch = %d/%d/%d, want %d/%d/%d", r.reads.Load(), r.creates.Load(), r.patches.Load(), reads, creates, patches)
	}
}

func TestMessageReconciler(t *testing.T) {
	s := scheme(t)
	m := newMessage("default", "greeting")
	m.UID = "owner"
	suspended := *m
	suspended.Spec.Suspended = true
	replacement := *m
	replacement.UID = "replacement"
	now := metav1.Now()
	deleting := *m
	deleting.DeletionTimestamp, deleting.Finalizers = &now, []string{"example.go4t.dev/hold"}
	deletingSuspended := deleting
	deletingSuspended.Spec.Suspended = true

	ref := metav1.NewControllerRef(m, api.GroupVersion.WithKind("Message"))
	drifted := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: m.Namespace, Name: m.Name, UID: "child", ResourceVersion: "1",
			OwnerReferences: []metav1.OwnerReference{*ref},
		},
		Data: map[string]string{"message": "old", "unrelated": "preserve"},
	}
	current := drifted.DeepCopy()
	current.Data["message"] = m.Spec.Message
	foreign := drifted.DeepCopy()
	foreign.OwnerReferences = nil
	terminating := drifted.DeepCopy()
	terminating.DeletionTimestamp, terminating.Finalizers = &now, []string{"example.go4t.dev/hold"}

	for _, tc := range []struct {
		name    string
		primary *api.Message
		child   *corev1.ConfigMap
		reads   int32
	}{
		{"missing primary", nil, drifted, 1},
		{"unchanged", m, current, 2},
		{"suspended with drift", &suspended, drifted, 2},
		{"lost ownership", m, foreign, 2},
		{"replaced primary", &replacement, drifted, 2},
		{"terminating child", m, terminating, 2},
		{"deleting primary", &deleting, drifted, 1},
		{"deleting while suspended", &deletingSuspended, drifted, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := fake.NewClientBuilder().WithScheme(s).WithObjects(tc.child)
			if tc.primary != nil {
				b.WithObjects(tc.primary)
			}
			c := &recorder{Client: b.Build()}
			must(t, reconcileMessage(t, c, m))
			c.check(t, tc.reads, 0, 0)
			got := &corev1.ConfigMap{}
			must(t, c.Client.Get(t.Context(), client.ObjectKeyFromObject(m), got))
			if got.UID != tc.child.UID || got.ResourceVersion != tc.child.ResourceVersion {
				t.Fatal("read-only pass changed the child")
			}
		})
	}
}

func TestReadFailures(t *testing.T) {
	m := newMessage("default", "greeting")
	m.UID = "owner"
	unavailable := errors.New("read unavailable")
	for _, tc := range []struct {
		name    string
		primary bool
		reads   int32
	}{
		{"primary", true, 1},
		{"child", false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := fake.NewClientBuilder().WithScheme(scheme(t)).WithObjects(m).WithInterceptorFuncs(interceptor.Funcs{
				Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					if _, primary := obj.(*api.Message); primary == tc.primary {
						return unavailable
					}
					return c.Get(ctx, key, obj, opts...)
				},
			}).Build()
			c := &recorder{Client: server}
			if err := reconcileMessage(t, c, m); !errors.Is(err, unavailable) {
				t.Fatalf("Reconcile: got %v, want read error", err)
			}
			c.check(t, tc.reads, 0, 0)
		})
	}
}

func TestLostCreateReply(t *testing.T) {
	m := newMessage("default", "greeting")
	m.UID = "owner"
	s := scheme(t)
	stale := fake.NewClientBuilder().WithScheme(s).WithObjects(m).Build()
	lost := errors.New("create reply lost")
	server := fake.NewClientBuilder().WithScheme(s).WithObjects(m).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			obj.SetUID("accepted")
			if err := c.Create(ctx, obj, opts...); err != nil {
				return err
			}
			return lost
		},
	}).Build()
	first := &recorder{Client: server, cache: stale}
	if err := reconcileMessage(t, first, m); !errors.Is(err, lost) {
		t.Fatalf("create: %v, want lost reply", err)
	}
	first.check(t, 2, 1, 0)
	created := childOf(t, server, m, "Message", "message", m.Spec.Message)

	// Restart while the cache still reports Missing. A fixed-name create must
	// lose to the accepted object; only a later pass sees the winner.
	restart := &recorder{Client: server, cache: stale}
	if err := reconcileMessage(t, restart, m); !apierrors.IsAlreadyExists(err) {
		t.Fatalf("stale create: %v, want AlreadyExists", err)
	}
	restart.check(t, 2, 1, 0)
	fresh := &recorder{Client: server}
	must(t, reconcileMessage(t, fresh, m))
	fresh.check(t, 2, 0, 0)
	if cm := childOf(t, server, m, "Message", "message", m.Spec.Message); cm.UID != created.UID || cm.ResourceVersion != created.ResourceVersion {
		t.Fatal("restart replaced or rewrote the accepted child")
	}
}

func TestBannerReconciler(t *testing.T) {
	b := &api.Banner{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "news", UID: "banner"},
		Spec:       api.BannerSpec{Text: "open"},
	}
	c := fake.NewClientBuilder().WithScheme(scheme(t)).WithObjects(b).Build()
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(b)}
	r := &other.Reconciler{Client: c}
	_, err := r.Reconcile(t.Context(), req)
	must(t, err)
	if err := c.Get(t.Context(), req.NamespacedName, &corev1.ConfigMap{}); !apierrors.IsNotFound(err) {
		t.Fatalf("disabled banner: ConfigMap get = %v, want NotFound", err)
	}
	must(t, c.Get(t.Context(), req.NamespacedName, b))
	b.Spec.Enabled = true
	must(t, c.Update(t.Context(), b))
	_, err = r.Reconcile(t.Context(), req)
	must(t, err)
	childOf(t, c, b, "Banner", "banner", b.Spec.Text)
}
