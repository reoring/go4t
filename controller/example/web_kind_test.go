package example_test

import (
	"net"
	"testing"

	"github.com/reoring/go4t/controller/example/api"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The dedicated cluster must already contain the tagged image used by
// createWebApplication. No registry, image loading or kubeconfig discovery here.
func TestKindWebApplication(t *testing.T) {
	cfg := kindConfig(t)
	c, ns := kindFixtures(t, cfg, "go4t-web-", webCRDs()...)
	ctx := t.Context()
	db := createDatabase(t, c, ns.Name, "database")
	reportDatabaseReady(t, c, db, db.Generation)
	secret := createSecret(t, c, ns.Name, "credentials")
	app := createWebApplication(t, c, db, secret)
	r, traffic := startWebManager(t, cfg, c, ns.Name)
	awaitWeb(t, c, r, app, metav1.ConditionTrue, "Synchronized")
	cm, d, svc := webChildren(t, c, app)
	pod := servingPod(t, c, app, d)
	if net.ParseIP(svc.Spec.ClusterIP) == nil {
		t.Fatalf("Service has no allocated address: %q", svc.Spec.ClusterIP)
	}
	quietWeb(t, r, traffic)

	// A config-only edit must roll the pod template, not replace the Service
	// or report the old Deployment's availability as the new generation's.
	app.Spec.Config = "version=2\n"
	must(t, c.Update(ctx, app))
	awaitWeb(t, c, r, app, metav1.ConditionTrue, "Synchronized")
	updated, rolled, routed := webChildren(t, c, app)
	nextPod := servingPod(t, c, app, rolled)
	if updated.UID != cm.UID || rolled.UID != d.UID || routed.UID != svc.UID || routed.Spec.ClusterIP != svc.Spec.ClusterIP ||
		rolled.Generation <= d.Generation || rolled.Spec.Template.Annotations[digestKey] == d.Spec.Template.Annotations[digestKey] || nextPod.UID == pod.UID {
		t.Fatal("config change did not roll a new pod in place with stable Service allocation")
	}
	quietWeb(t, r, traffic)

	// Tear down while the creation gate is closed. The manager stays running;
	// the controller transport must send no DELETE, even for a missing parent.
	must(t, c.Delete(ctx, db, client.Preconditions{UID: &db.UID}))
	awaitWeb(t, c, r, app, metav1.ConditionFalse, "DatabaseMissing")
	quietWeb(t, r, traffic)
	if len(app.Finalizers) != 0 {
		t.Fatalf("GC-only primary has finalizers: %v", app.Finalizers)
	}
	must(t, c.Delete(ctx, app, client.Preconditions{UID: &app.UID}, client.PropagationPolicy(metav1.DeletePropagationBackground)))
	for _, obj := range []client.Object{app, updated, rolled, routed, nextPod} {
		waitDeleted(t, ctx, c, obj)
	}
	remaining := &metav1.PartialObjectMetadata{}
	remaining.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("Secret"))
	must(t, c.Get(ctx, client.ObjectKeyFromObject(secret), remaining))
	if remaining.UID != secret.UID || remaining.ResourceVersion != secret.ResourceVersion {
		t.Fatal("garbage collection changed the referenced, unowned Secret")
	}
	quietWeb(t, r, traffic)
}

func servingPod(t *testing.T, c client.Reader, app *api.WebApplication, d *appsv1.Deployment) *corev1.Pod {
	t.Helper()
	n := app.Spec.Replicas
	if d.Status.ObservedGeneration != d.Generation || d.Status.Replicas != n || d.Status.UpdatedReplicas != n || d.Status.AvailableReplicas != n {
		t.Fatalf("Ready with incomplete Deployment generation %d: %+v", d.Generation, d.Status)
	}
	pods := &corev1.PodList{}
	must(t, c.List(t.Context(), pods, client.InNamespace(app.Namespace), client.MatchingLabels{ownerLabel: string(app.UID)}))
	for i := range pods.Items {
		pod := &pods.Items[i]
		if !pod.DeletionTimestamp.IsZero() || pod.Status.Phase != corev1.PodRunning || pod.Annotations[digestKey] != d.Spec.Template.Annotations[digestKey] {
			continue
		}
		for _, condition := range pod.Status.Conditions {
			if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
				return pod
			}
		}
	}
	t.Fatalf("no running Ready pod for Deployment generation %d", d.Generation)
	return nil
}
