package example_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/controller/example/api"
	"github.com/reoring/go4t/controller/example/message"
	"github.com/reoring/go4t/controller/example/other"
	corev1 "k8s.io/api/core/v1"
	ext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metrics "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

// The application, not the recipe, owns the CRD schemas.
func primaryCRD(kind, flag, text string) *ext.CustomResourceDefinition {
	return exampleCRD(kind, ext.JSONSchemaProps{
		Type: "object", Required: []string{"spec"},
		Properties: map[string]ext.JSONSchemaProps{
			"spec": {
				Type: "object", Required: []string{flag, text},
				Properties: map[string]ext.JSONSchemaProps{flag: {Type: "boolean"}, text: {Type: "string"}},
			},
		},
	})
}

func exampleCRD(kind string, schema ext.JSONSchemaProps) *ext.CustomResourceDefinition {
	singular := strings.ToLower(kind)
	plural := singular + "s"
	return &ext.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: plural + "." + api.GroupVersion.Group},
		Spec: ext.CustomResourceDefinitionSpec{
			Group: api.GroupVersion.Group,
			Scope: ext.NamespaceScoped,
			Names: ext.CustomResourceDefinitionNames{Plural: plural, Singular: singular, Kind: kind, ListKind: kind + "List"},
			Versions: []ext.CustomResourceDefinitionVersion{{
				Name: api.GroupVersion.Version, Served: true, Storage: true,
				Schema: &ext.CustomResourceValidation{OpenAPIV3Schema: &schema},
			}},
		},
	}
}

func TestEnvtest(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("set KUBEBUILDER_ASSETS to the envtest binary directory")
	}
	s := scheme(t)
	env := &envtest.Environment{
		UseExistingCluster: new(false), // Never honor USE_EXISTING_CLUSTER here.
		Scheme:             s,
		CRDs: append([]*ext.CustomResourceDefinition{
			primaryCRD("Message", "suspended", "message"),
			primaryCRD("Banner", "enabled", "text"),
		}, webCRDs()...),
	}
	cfg, err := env.Start()
	if env.Config != nil {
		t.Cleanup(func() { must(t, env.Stop()) })
	}
	must(t, err)
	c, err := client.New(cfg, client.Options{Scheme: s})
	must(t, err)
	t.Run("VersionConflict", func(t *testing.T) { testVersionConflict(t, c) })
	t.Run("UIDReplacement", func(t *testing.T) { testUIDReplacement(t, c) })
	t.Run("ManagerWatches", func(t *testing.T) { testManagerWatches(t, cfg, c) })
	t.Run("WebStatus", func(t *testing.T) { testWebStatus(t, cfg, c) })
	t.Run("WebManagerWatches", func(t *testing.T) { testWebManagerWatches(t, cfg, c) })
}

func testVersionConflict(t *testing.T, c client.Client) {
	ctx := t.Context()
	m := newMessage("default", "conflict")
	m.Spec.Message = ""
	must(t, c.Create(ctx, m))
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: m.Namespace, Name: m.Name,
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(m, api.GroupVersion.WithKind("Message"))},
		},
		Data: map[string]string{"other": "before"},
	}
	must(t, c.Create(ctx, cm))
	stale := fake.NewClientBuilder().WithScheme(c.Scheme()).WithObjects(m, cm.DeepCopy()).Build()
	cm.Data["other"] = "after"
	cm.Annotations = map[string]string{"source": "another writer"}
	must(t, c.Update(ctx, cm))

	// The missing data key is drift even when the desired value is empty.
	lag := &recorder{Client: c, cache: stale}
	if err := reconcileMessage(t, lag, m); !apierrors.IsConflict(err) {
		t.Fatalf("stale patch: got %v, want Conflict", err)
	}
	lag.check(t, 2, 0, 1)
	current := &corev1.ConfigMap{}
	must(t, c.Get(ctx, client.ObjectKeyFromObject(cm), current))
	if current.ResourceVersion != cm.ResourceVersion {
		t.Fatal("stale pass changed the concurrent writer's result")
	}
	fresh := &recorder{Client: c}
	must(t, reconcileMessage(t, fresh, m))
	fresh.check(t, 2, 0, 1)
	fixed := childOf(t, c, m, "Message", "message", "")
	if fixed.UID != cm.UID || fixed.Data["other"] != "after" || fixed.Annotations["source"] != "another writer" {
		t.Fatal("repair replaced the child or lost unrelated fields")
	}
}

func testUIDReplacement(t *testing.T, c client.Client) {
	ctx := t.Context()
	m := newMessage("default", "replacement")
	must(t, c.Create(ctx, m))
	must(t, reconcileMessage(t, c, m))
	old := childOf(t, c, m, "Message", "message", m.Spec.Message)
	m.Spec.Message = "updated"
	must(t, c.Update(ctx, m))
	must(t, c.Delete(ctx, old))
	foreign := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Namespace: m.Namespace, Name: m.Name},
		Data:       map[string]string{"message": "foreign"},
	}
	must(t, c.Create(ctx, foreign))
	// A real replacement advances both tokens. Also hold resourceVersion
	// constant to prove the UID precondition works independently.
	for _, rv := range []string{old.ResourceVersion, foreign.ResourceVersion} {
		observed := old.DeepCopy()
		observed.ResourceVersion = rv
		stale := fake.NewClientBuilder().WithScheme(c.Scheme()).WithObjects(m, observed).Build()
		lag := &recorder{Client: c, cache: stale}
		if err := reconcileMessage(t, lag, m); !apierrors.IsConflict(err) && !apierrors.IsInvalid(err) {
			t.Fatalf("stale UID patch (version %s): got %v, want API rejection", rv, err)
		}
		lag.check(t, 2, 0, 1)
	}
	fresh := &recorder{Client: c}
	must(t, reconcileMessage(t, fresh, m))
	fresh.check(t, 2, 0, 0)
	got := &corev1.ConfigMap{}
	must(t, c.Get(ctx, client.ObjectKeyFromObject(m), got))
	if got.UID != foreign.UID || got.ResourceVersion != foreign.ResourceVersion || got.Data["message"] != "foreign" || metav1.GetControllerOf(got) != nil {
		t.Fatal("replacement was adopted, overwritten or replaced")
	}
}

func managerOptions(c client.Client, namespace string) ctrl.Options {
	return ctrl.Options{
		Scheme:  c.Scheme(),
		Cache:   cache.Options{DefaultNamespaces: map[string]cache.Config{namespace: {}}},
		Metrics: metrics.Options{BindAddress: "0"},
	}
}

func startManager(t *testing.T, mgr ctrl.Manager) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- mgr.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			must(t, err)
		case <-time.After(10 * time.Second):
			t.Error("manager did not stop after cancellation")
		}
	})
}

func testManagerWatches(t *testing.T, cfg *rest.Config, c client.Client) {
	ctx := t.Context()
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "watches-"}}
	must(t, c.Create(ctx, ns))
	m := newMessage(ns.Name, "greeting")
	foreign := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: m.Namespace, Name: m.Name}}
	must(t, c.Create(ctx, foreign))
	must(t, c.Create(ctx, m))
	mgr, err := ctrl.NewManager(cfg, managerOptions(c, ns.Name))
	must(t, err)
	messages := &recorder{Client: mgr.GetClient()}
	banners := &recorder{Client: mgr.GetClient()}
	must(t, (&message.Reconciler{Client: messages}).SetupWithManager(mgr))
	must(t, (&other.Reconciler{Client: banners}).SetupWithManager(mgr))
	startManager(t, mgr)

	// Wait for the actual controller to see the foreign occupant before
	// deleting it. No primary event or manual Reconcile drives recovery.
	awaitChild(t, c, messages, m, func(cm *corev1.ConfigMap) bool { return cm.ResourceVersion == foreign.ResourceVersion })
	quiet(t, messages, 0, 0)
	must(t, c.Delete(ctx, foreign, client.Preconditions{UID: &foreign.UID}))
	awaitChild(t, c, messages, m, func(cm *corev1.ConfigMap) bool { return cm.UID != foreign.UID && cm.Data["message"] == m.Spec.Message })
	cm := childOf(t, c, m, "Message", "message", m.Spec.Message)
	cm.Data["message"] = "drift"
	cm.Data["other"] = "preserve"
	cm.Labels = map[string]string{"source": "user"}
	must(t, c.Update(ctx, cm))
	awaitChild(t, c, messages, m, func(cm *corev1.ConfigMap) bool { return cm.Data["message"] == m.Spec.Message })
	fixed := childOf(t, c, m, "Message", "message", m.Spec.Message)
	if fixed.UID != cm.UID || fixed.Data["other"] != "preserve" || fixed.Labels["source"] != "user" {
		t.Fatal("watch-driven repair lost unrelated data, labels or identity")
	}
	quiet(t, messages, 1, 1)
	if got := childOf(t, c, m, "Message", "message", m.Spec.Message); got.ResourceVersion != fixed.ResourceVersion {
		t.Fatal("repaired ConfigMap did not settle")
	}

	// Data drift alone does not grant permission. Restoring only the
	// controller reference must wake the blocked Message again.
	owners := fixed.OwnerReferences
	fixed.OwnerReferences = nil
	fixed.Data["message"] = "foreign"
	must(t, c.Update(ctx, fixed))
	awaitChild(t, c, messages, m, func(cm *corev1.ConfigMap) bool { return cm.ResourceVersion == fixed.ResourceVersion })
	quiet(t, messages, 1, 1)
	fixed.OwnerReferences = owners
	must(t, c.Update(ctx, fixed))
	awaitChild(t, c, messages, m, func(cm *corev1.ConfigMap) bool { return cm.Data["message"] == m.Spec.Message })
	quiet(t, messages, 1, 2)

	// This key has no ConfigMap to wake the controller: the Banner watch
	// must process a new primary, using its positive enablement law.
	b := &api.Banner{ObjectMeta: metav1.ObjectMeta{Namespace: ns.Name, Name: "news"}, Spec: api.BannerSpec{Enabled: true, Text: "open"}}
	must(t, c.Create(ctx, b))
	awaitChild(t, c, banners, b, func(cm *corev1.ConfigMap) bool { return cm.Data["banner"] == b.Spec.Text })
	childOf(t, c, b, "Banner", "banner", b.Spec.Text)
}

// Require both an independent API read and a subsequent observation of the
// same version through the manager's cached client.
func awaitChild(t *testing.T, c client.Reader, r *recorder, parent client.Object, ready func(*corev1.ConfigMap) bool) {
	t.Helper()
	key := client.ObjectKeyFromObject(parent)
	err := wait.PollUntilContextTimeout(t.Context(), 25*time.Millisecond, 10*time.Second, true, func(ctx context.Context) (bool, error) {
		cm := &corev1.ConfigMap{}
		if err := c.Get(ctx, key, cm); err != nil {
			return false, client.IgnoreNotFound(err)
		}
		return ready(cm) && r.childRV.Load() == cm.ResourceVersion, nil
	})
	if err != nil {
		t.Fatalf("waiting for %s: %v (last observed version %v, creates %d, patches %d)", key, err, r.childRV.Load(), r.creates.Load(), r.patches.Load())
	}
}

func quiet(t *testing.T, r *recorder, creates, patches int32) {
	t.Helper()
	quietFor(t, r, creates, patches, 200*time.Millisecond)
}

func quietFor(t *testing.T, r *recorder, creates, patches int32, duration time.Duration) {
	t.Helper()
	// Allow already queued notifications to drain. An extra write or a
	// perpetual requeue must fail, even if the server elides no-op updates.
	reads := r.reads.Load()
	since := time.Now()
	err := wait.PollUntilContextTimeout(t.Context(), 25*time.Millisecond, 2*time.Second+duration, false, func(context.Context) (bool, error) {
		if n := r.reads.Load(); n != reads {
			reads, since = n, time.Now()
		}
		return time.Since(since) >= duration, nil
	})
	if err != nil {
		t.Fatalf("controller did not settle: %v", err)
	}
	r.check(t, reads, creates, patches)
}
