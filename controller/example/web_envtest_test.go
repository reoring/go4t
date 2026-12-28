package example_test

import (
	"context"
	"testing"
	"time"

	"github.com/reoring/go4t/controller/example/api"
	"github.com/reoring/go4t/controller/example/web"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Freeze only the primary. Dependency reads, defaulted children and the
// eventual conditional status write still go to the real API server.
type frozenPrimary struct {
	client.Reader
	app *api.WebApplication
}

func (r frozenPrimary) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if app, ok := obj.(*api.WebApplication); ok && key == client.ObjectKeyFromObject(r.app) {
		r.app.DeepCopyInto(app)
		return nil
	}
	return r.Reader.Get(ctx, key, obj, opts...)
}

// envtest has no Deployment controller. Only the Kind test relies on a real rollout.
func reportRollout(t *testing.T, c client.Client, d *appsv1.Deployment) {
	t.Helper()
	n := *d.Spec.Replicas
	d.Status = appsv1.DeploymentStatus{
		ObservedGeneration: d.Generation, Replicas: n, ReadyReplicas: n, UpdatedReplicas: n, AvailableReplicas: n,
	}
	must(t, c.Status().Update(t.Context(), d))
}

func testWebStatus(t *testing.T, cfg *rest.Config, c client.Client) {
	ctx := t.Context()
	db := createDatabase(t, c, "default", "db")
	reportDatabaseReady(t, c, db, db.Generation)
	secret := createSecret(t, c, db.Namespace, "credentials")
	app := createWebApplication(t, c, db, secret)
	key := client.ObjectKeyFromObject(app)
	must(t, c.Status().Patch(ctx, app, client.RawPatch(types.MergePatchType, []byte(`{"status":{"external":"keep"}}`))))
	traffic := new(webTraffic)
	server, err := client.New(traffic.config(cfg), client.Options{Scheme: c.Scheme()})
	must(t, err)
	reads := int32(7) // first publication also observes the raw /status shape
	pass := func(snapshot *api.WebApplication, creates, patches int32) error {
		t.Helper()
		r := &recorder{Client: server}
		if snapshot != nil {
			r.cache = frozenPrimary{Reader: server, app: snapshot}
		}
		before := traffic.writes.Load()
		result, err := (&web.Reconciler{Client: r}).Reconcile(ctx, ctrl.Request{NamespacedName: key})
		r.check(t, reads, creates, patches)
		if writes := traffic.writes.Load() - before; writes != creates+patches {
			t.Fatalf("HTTP writes per pass = %d, want %d", writes, creates+patches)
		}
		if err == nil && result.IsZero() != (patches == 0) {
			t.Fatalf("expected a requeue only after publishing status, got %+v", result)
		}
		return err
	}
	must(t, pass(nil, 0, 1))
	reads = 6
	wire := &unstructured.Unstructured{}
	wire.SetGroupVersionKind(api.GroupVersion.WithKind("WebApplication"))
	must(t, c.Get(ctx, key, wire))
	if val, ok, err := unstructured.NestedString(wire.Object, "status", "external"); err != nil || !ok || val != "keep" {
		t.Fatalf("first Ready patch lost unmodeled status: %q %v", val, err)
	}
	must(t, c.Get(ctx, key, app))
	if !readyIs(app, metav1.ConditionFalse, "Progressing") {
		t.Fatalf("first write was not Progressing: %+v", app.Status)
	}
	must(t, pass(nil, 1, 0))
	childOf(t, c, app, "WebApplication", "app.conf", app.Spec.Config)
	must(t, pass(nil, 1, 0))
	must(t, c.Get(ctx, key, &appsv1.Deployment{}))
	must(t, pass(nil, 1, 0))
	_, d, _ := webChildren(t, c, app)
	must(t, pass(nil, 0, 1))
	must(t, pass(nil, 0, 0))
	must(t, c.Get(ctx, key, app))
	if !readyIs(app, metav1.ConditionFalse, "RollingOut") {
		t.Fatalf("unavailable Deployment: %+v", app.Status)
	}
	reportRollout(t, c, d)

	// A later condition writer wins first, then a spec writer. Neither stale
	// success may overwrite the winner or promote its observation to V2.
	stale := app.DeepCopyObject().(*api.WebApplication)
	transition := metav1.NewTime(time.Unix(100, 0).UTC())
	meta.FindStatusCondition(app.Status.Conditions, "Ready").LastTransitionTime = transition
	meta.SetStatusCondition(&app.Status.Conditions, metav1.Condition{
		Type: "Audited", Status: metav1.ConditionTrue, Reason: "Reviewed", Message: "preserve", LastTransitionTime: transition,
	})
	must(t, c.Status().Update(ctx, app))
	reject := func(snapshot *api.WebApplication) {
		t.Helper()
		if err := pass(snapshot, 0, 1); !apierrors.IsConflict(err) && !apierrors.IsInvalid(err) {
			t.Fatalf("stale status patch: got %v, want API rejection", err)
		}
		current := &api.WebApplication{}
		must(t, c.Get(ctx, key, current))
		if current.ResourceVersion != app.ResourceVersion {
			t.Fatal("rejected status pass changed the concurrent writer's result")
		}
	}
	reject(stale)
	stale = app.DeepCopyObject().(*api.WebApplication)
	app.Spec.Config = "version=2\n"
	must(t, c.Update(ctx, app))
	reject(stale)
	must(t, pass(nil, 0, 1))
	must(t, c.Get(ctx, key, app))
	audited := meta.FindStatusCondition(app.Status.Conditions, "Audited")
	if app.Generation == stale.Generation || !readyIs(app, metav1.ConditionFalse, "Progressing") ||
		!meta.FindStatusCondition(app.Status.Conditions, "Ready").LastTransitionTime.Equal(&transition) ||
		audited == nil || audited.Status != metav1.ConditionTrue || audited.Reason != "Reviewed" || audited.Message != "preserve" || !audited.LastTransitionTime.Equal(&transition) {
		t.Fatalf("fresh V2 publication lost generation, transition time or sibling: %+v", app.Status)
	}

	// Hold the version equal to isolate the UID precondition on /status.
	must(t, c.Delete(ctx, app, client.Preconditions{UID: &app.UID}))
	app = createWebApplication(t, c, db, secret)
	stale.ResourceVersion = app.ResourceVersion
	reject(stale)
	traffic.check(t)
}

func testWebManagerWatches(t *testing.T, cfg *rest.Config, c client.Client) {
	ctx := t.Context()
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "web-watches-"}}
	must(t, c.Create(ctx, ns))
	db := createDatabase(t, c, ns.Name, "first")
	reportDatabaseReady(t, c, db, db.Generation-1)
	secret := createSecret(t, c, ns.Name, "credentials")
	app := createWebApplication(t, c, db, secret)
	foreign := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: ns.Name, Name: app.Name}}
	must(t, c.Create(ctx, foreign))
	r, traffic := startWebManager(t, cfg, c, ns.Name)
	awaitWeb(t, c, r, app, metav1.ConditionFalse, "DatabasePending")
	quietWeb(t, r, traffic)

	// Only a Database status event, then only a non-owned child deletion.
	reportDatabaseReady(t, c, db, db.Generation)
	awaitWeb(t, c, r, app, metav1.ConditionFalse, "ChildBlocked")
	awaitChild(t, c, r, app, func(cm *corev1.ConfigMap) bool { return cm.ResourceVersion == foreign.ResourceVersion })
	quietWeb(t, r, traffic)
	must(t, c.Delete(ctx, foreign, client.Preconditions{UID: &foreign.UID}))
	awaitWeb(t, c, r, app, metav1.ConditionFalse, "RollingOut")
	cm, d, svc := webChildren(t, c, app)
	reportRollout(t, c, d)
	awaitWeb(t, c, r, app, metav1.ConditionTrue, "Synchronized")
	quietWeb(t, r, traffic)

	cm.Data["app.conf"], cm.Data["sibling"] = "drift", "keep"
	cm.BinaryData = map[string][]byte{"bytes": []byte("untouched")}
	must(t, c.Update(ctx, cm))
	awaitChild(t, c, r, app, func(got *corev1.ConfigMap) bool { return got.Data["app.conf"] == app.Spec.Config })
	awaitWeb(t, c, r, app, metav1.ConditionTrue, "Synchronized")
	fixed := childOf(t, c, app, "WebApplication", "app.conf", app.Spec.Config)
	if fixed.UID != cm.UID || fixed.Data["sibling"] != "keep" || string(fixed.BinaryData["bytes"]) != "untouched" {
		t.Fatal("ConfigMap repair replaced the child or dropped sibling keys")
	}

	// Put siblings first in both lists to distinguish keyed repairs from
	// whole-list replacement or a positional write to the first element.
	pod := &d.Spec.Template
	pod.Labels["user"] = "keep"
	pod.Annotations["user"] = "keep"
	pod.Spec.Containers[0].Image = "example.invalid/drift:v1"
	pod.Spec.Containers = append([]corev1.Container{{Name: "sidecar", Image: "example.invalid/sidecar:v1"}}, pod.Spec.Containers...)
	must(t, c.Update(ctx, d))
	awaitWeb(t, c, r, app, metav1.ConditionFalse, "RollingOut")
	_, repaired, _ := webChildren(t, c, app)
	template := repaired.Spec.Template
	if repaired.UID != d.UID || repaired.Generation <= d.Generation || template.Labels["user"] != "keep" || template.Annotations["user"] != "keep" ||
		len(template.Spec.Containers) != 2 || template.Spec.Containers[0].Name != "sidecar" || template.Spec.Containers[0].Image != "example.invalid/sidecar:v1" ||
		template.Spec.RestartPolicy != corev1.RestartPolicyAlways || template.Spec.DNSPolicy != corev1.DNSClusterFirst || repaired.Spec.Strategy.RollingUpdate == nil {
		t.Fatal("Deployment repair replaced the child or lost sibling fields or API defaults")
	}
	reportRollout(t, c, repaired)
	awaitWeb(t, c, r, app, metav1.ConditionTrue, "Synchronized")

	svc.Spec.Ports[0].Port++
	svc.Spec.Ports = append([]corev1.ServicePort{{Name: "metrics", Port: 9090}}, svc.Spec.Ports...)
	must(t, c.Update(ctx, svc))
	key := client.ObjectKeyFromObject(app)
	current := &corev1.Service{}
	must(t, wait.PollUntilContextTimeout(ctx, 25*time.Millisecond, 10*time.Second, true, func(ctx context.Context) (bool, error) {
		if err := c.Get(ctx, key, current); err != nil {
			return false, err
		}
		return hasWebPort(current, app.Spec.Port), nil
	}))
	if current.UID != svc.UID || current.Spec.ClusterIP != svc.Spec.ClusterIP || current.Spec.SessionAffinity != corev1.ServiceAffinityNone ||
		len(current.Spec.Ports) != 2 || current.Spec.Ports[0].Name != "metrics" || current.Spec.Ports[0].Port != 9090 {
		t.Fatal("Service repair lost allocation, default or sibling port")
	}
	awaitWeb(t, c, r, app, metav1.ConditionTrue, "Synchronized")
	quietWeb(t, r, traffic)

	// Retarget both indexes. Neither new dependency shares the old name.
	next := createDatabase(t, c, ns.Name, "second")
	newSecret := createSecret(t, c, ns.Name, "rotated")
	app.Spec.DatabaseRef, app.Spec.SecretRef = reference(next), reference(newSecret)
	must(t, c.Update(ctx, app))
	awaitWeb(t, c, r, app, metav1.ConditionFalse, "DatabasePending")
	quietWeb(t, r, traffic)
	reportDatabaseReady(t, c, next, next.Generation)
	awaitWeb(t, c, r, app, metav1.ConditionFalse, "RollingOut")
	cm, d, svc = webChildren(t, c, app)
	reportRollout(t, c, d)
	awaitWeb(t, c, r, app, metav1.ConditionTrue, "Synchronized")
	quietWeb(t, r, traffic)
	must(t, c.Delete(ctx, newSecret, client.Preconditions{UID: &newSecret.UID}))
	awaitWeb(t, c, r, app, metav1.ConditionFalse, "SecretMissing")
	quietWeb(t, r, traffic)
	replacement := createSecret(t, c, ns.Name, newSecret.Name)
	awaitWeb(t, c, r, app, metav1.ConditionFalse, "SecretReplaced")
	preservedCM, preservedDeployment, preservedService := webChildren(t, c, app)
	if preservedCM.ResourceVersion != cm.ResourceVersion || preservedDeployment.ResourceVersion != d.ResourceVersion || preservedService.ResourceVersion != svc.ResourceVersion {
		t.Fatal("dependency loss or UID replacement rewrote a child")
	}
	app.Spec.SecretRef = reference(replacement)
	must(t, c.Update(ctx, app))
	awaitWeb(t, c, r, app, metav1.ConditionTrue, "Synchronized")
	quietWeb(t, r, traffic)
}
