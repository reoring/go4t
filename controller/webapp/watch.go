package webapp

import (
	"context"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const (
	dependencyIndex = "go4t.dev/web-dependencies"
	databasePrefix  = "database/"
	secretPrefix    = "secret/"
)

// SetupWithManager watches status as well as spec. A primary update wakes a
// retargeted binding; a same-key child event matters even for a foreign owner.
func (b Binding[P, D]) SetupWithManager(mgr ctrl.Manager, r reconcile.Reconciler) error {
	primary := b.NewPrimary()
	gvk, err := mgr.GetClient().GroupVersionKindFor(primary)
	if err != nil {
		return fmt.Errorf("resolve primary kind: %w", err)
	}
	// List through the typed primary informer, not a separate unstructured
	// or metadata cache, so the registered field index is available.
	gvk.Kind += "List"
	object, err := mgr.GetScheme().New(gvk)
	if err != nil {
		return fmt.Errorf("resolve primary list: %w", err)
	}
	list, ok := object.(client.ObjectList)
	if !ok {
		return fmt.Errorf("%s is not a primary list", gvk)
	}
	if err := mgr.GetFieldIndexer().IndexField(context.Background(), primary, dependencyIndex, b.dependencyKeys); err != nil {
		return fmt.Errorf("index primary dependencies: %w", err)
	}
	return ctrl.NewControllerManagedBy(mgr).
		For(primary).
		Watches(b.NewDatabase(), dependencyWatch(mgr.GetCache(), list, databasePrefix)).
		WatchesMetadata(secretMetadata(), dependencyWatch(mgr.GetCache(), list, secretPrefix)).
		Watches(&corev1.ConfigMap{}, &handler.EnqueueRequestForObject{}).
		Watches(&appsv1.Deployment{}, &handler.EnqueueRequestForObject{}).
		Watches(&corev1.Service{}, &handler.EnqueueRequestForObject{}).
		Complete(r)
}

// Index intent, not successful observations. A missing or replaced dependency
// must still wake the referencing primary when the name next changes hands.
func (b Binding[P, D]) dependencyKeys(object client.Object) []string {
	spec := b.Project(object.(P))
	return []string{databasePrefix + spec.Database.Name, secretPrefix + spec.Secret.Name}
}

func dependencyWatch(cache client.Reader, prototype client.ObjectList, prefix string) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, object client.Object) []reconcile.Request {
		list := prototype.DeepCopyObject().(client.ObjectList)
		match := client.MatchingFields{dependencyIndex: prefix + object.GetName()}
		if err := cache.List(ctx, list, client.InNamespace(object.GetNamespace()), match); err != nil {
			log.FromContext(ctx).Error(err, "list primaries for dependency", "key", client.ObjectKeyFromObject(object))
			return nil
		}
		requests := make([]reconcile.Request, 0, meta.LenList(list))
		err := meta.EachListItem(list, func(item runtime.Object) error {
			primary, ok := item.(client.Object)
			if !ok {
				return fmt.Errorf("unexpected primary list item %T", item)
			}
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(primary)})
			return nil
		})
		if err != nil {
			log.FromContext(ctx).Error(err, "read indexed primaries")
			return nil
		}
		return requests
	})
}
