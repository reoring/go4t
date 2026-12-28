package webapp

import (
	"testing"

	"github.com/reoring/go4t/controller/example/api"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
)

func TestIndexedDependencyEvents(t *testing.T) {
	ctx := t.Context()
	app := lifecycleApp()
	otherNamespace := lifecycleApp()
	otherNamespace.Namespace = "other"
	// Both names occur in the same namespace but on opposite dependency kinds.
	swapped := lifecycleApp()
	swapped.Name = "swapped"
	swapped.Spec.DatabaseRef, swapped.Spec.SecretRef = app.Spec.SecretRef, app.Spec.DatabaseRef
	b := lifecycleBinding(nil)
	c := lifecycleClient(t, app, swapped, otherNamespace).WithIndex(b.NewPrimary(), dependencyIndex, b.dependencyKeys).Build()
	dbWatch := dependencyWatch(c, &api.WebApplicationList{}, databasePrefix)
	secretWatch := dependencyWatch(c, &api.WebApplicationList{}, secretPrefix)
	queue := workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[ctrl.Request]())
	defer queue.ShutDown()
	wantApp := func() {
		t.Helper()
		if queue.Len() != 1 {
			t.Fatalf("got %d requests, want only team/app", queue.Len())
		}
		req, _ := queue.Get()
		queue.Done(req)
		if req.NamespacedName != client.ObjectKeyFromObject(app) {
			t.Fatalf("woke %s, want team/app", req.NamespacedName)
		}
	}
	db := lifecycleDatabase()
	pending := lifecycleDatabase()
	pending.Status.Conditions[0].Status = metav1.ConditionFalse
	dbWatch.Update(ctx, event.UpdateEvent{ObjectOld: pending, ObjectNew: db}, queue)
	wantApp()
	secret := secretMetadata()
	secret.Namespace, secret.Name, secret.UID = app.Namespace, app.Spec.SecretRef.Name, app.Spec.SecretRef.UID
	secretWatch.Delete(ctx, event.DeleteEvent{Object: secret}, queue)
	wantApp()
	secret.UID = "replacement"
	secretWatch.Create(ctx, event.CreateEvent{Object: secret}, queue)
	wantApp()

	// A changed reference, even to a missing target, changes reverse lookup.
	app.Spec.DatabaseRef = api.Reference{Name: "second", UID: "db-2"}
	if err := c.Update(ctx, app); err != nil {
		t.Fatal(err)
	}
	dbWatch.Delete(ctx, event.DeleteEvent{Object: db}, queue)
	if queue.Len() != 0 {
		t.Fatal("old Database still woke retargeted primary")
	}
	db.Name, db.UID = "second", "db-2"
	dbWatch.Create(ctx, event.CreateEvent{Object: db}, queue)
	wantApp()
}
