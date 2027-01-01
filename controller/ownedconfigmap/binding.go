package ownedconfigmap

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// SetupWithManager requires get/list/watch on both kinds and create/patch on
// ConfigMaps. A foreign occupant's deletion must wake the same key too.
func (b Binding[T]) SetupWithManager(mgr ctrl.Manager, r reconcile.Reconciler) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(b.New()).
		Watches(&corev1.ConfigMap{}, &handler.EnqueueRequestForObject{}).
		Complete(r)
}

// Reconcile makes at most one write. Watches drive the next observation on
// success; errors (including AlreadyExists and conflicts) go back to the queue.
func (b Binding[T]) Reconcile(ctx context.Context, c client.Client, req ctrl.Request) (ctrl.Result, error) {
	return b.ReconcileWithProjection(ctx, c, req, func(primary T) (bool, string, error) {
		input, value := b.Project(primary)
		return input, value, nil
	})
}

// ReconcileWithProjection uses project in place of Project. A failed
// projection stops the pass before observing the child or deciding an action.
func (b Binding[T]) ReconcileWithProjection(ctx context.Context, c client.Client, req ctrl.Request, project func(T) (bool, string, error)) (ctrl.Result, error) {
	primary := b.New()
	// Typed primaries use the client's scheme. For an unstructured primary
	// the kind is part of the requested identity and Get may overwrite it.
	var wantKind schema.GroupVersionKind
	if obj, ok := any(primary).(runtime.Unstructured); ok {
		wantKind = obj.GetObjectKind().GroupVersionKind()
	}
	if err := c.Get(ctx, req.NamespacedName, primary); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !primary.GetDeletionTimestamp().IsZero() {
		return ctrl.Result{}, nil
	}
	if req.Namespace == "" || client.ObjectKeyFromObject(primary) != req.NamespacedName || primary.GetUID() == "" {
		return ctrl.Result{}, fmt.Errorf("invalid namespaced primary identity for %s", req.NamespacedName)
	}
	gvk, err := c.GroupVersionKindFor(primary)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("resolve primary kind: %w", err)
	}
	if !wantKind.Empty() && gvk != wantKind {
		return ctrl.Result{}, fmt.Errorf("unexpected primary kind for %s", req.NamespacedName)
	}
	owner := metav1.OwnerReference{
		APIVersion: gvk.GroupVersion().String(), Kind: gvk.Kind,
		Name: primary.GetName(), UID: primary.GetUID(),
	}
	input, value, err := project(primary)
	if err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, b.syncChild(ctx, c, req.NamespacedName, owner, input, value)
}

func (b Binding[T]) syncChild(ctx context.Context, c client.Client, key client.ObjectKey, owner metav1.OwnerReference, input bool, value string) error {
	cm := &corev1.ConfigMap{}
	state := Missing
	if err := c.Get(ctx, key, cm); err == nil {
		if client.ObjectKeyFromObject(cm) != key {
			return fmt.Errorf("unexpected ConfigMap identity for %s", key)
		}
		state = classify(cm, owner, b.DataKey, value)
	} else if !apierrors.IsNotFound(err) {
		return fmt.Errorf("get ConfigMap %s: %w", key, err)
	}

	switch action := b.Decide(input, state); action {
	case Noop, Blocked, Wait:
		return nil
	case Create:
		if state != Missing {
			return fmt.Errorf("cannot create an observed ConfigMap %s", key)
		}
		// Ordinary garbage collection, without blocking the owner's deletion.
		owner.Controller = new(true)
		child := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name, OwnerReferences: []metav1.OwnerReference{owner}},
			Data:       map[string]string{b.DataKey: value},
		}
		if err := c.Create(ctx, child); err != nil {
			return fmt.Errorf("create ConfigMap %s: %w", key, err)
		}
	case PatchKey:
		if state != Drifted {
			return fmt.Errorf("ConfigMap %s is not an owned, live, drifted child", key)
		}
		if err := patchKey(ctx, c, cm, b.DataKey, value); err != nil {
			return fmt.Errorf("patch ConfigMap %s: %w", key, err)
		}
	default:
		return fmt.Errorf("unknown ConfigMap action %d", action)
	}
	return nil
}

func classify(cm *corev1.ConfigMap, owner metav1.OwnerReference, key, value string) Child {
	ref := metav1.GetControllerOfNoCopy(cm)
	if ref == nil || ref.UID != owner.UID || ref.Name != owner.Name || ref.Kind != owner.Kind || ref.APIVersion != owner.APIVersion {
		return Foreign
	}
	if !cm.DeletionTimestamp.IsZero() {
		return Terminating
	}
	if current, ok := cm.Data[key]; ok && current == value {
		return Current
	}
	return Drifted
}

func patchKey(ctx context.Context, c client.Client, cm *corev1.ConfigMap, key, value string) error {
	if cm.UID == "" || cm.ResourceVersion == "" {
		return fmt.Errorf("missing UID or resourceVersion")
	}
	if cm.Immutable != nil && *cm.Immutable {
		return fmt.Errorf("immutable ConfigMap")
	}
	if _, exists := cm.BinaryData[key]; exists {
		return fmt.Errorf("key %q is in binaryData", key)
	}
	// A sparse merge patch preserves even keys not seen by the cache. The
	// server enforces UID immutability and resourceVersion concurrency together.
	return c.Patch(ctx, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: cm.Namespace, Name: cm.Name,
			UID: cm.UID, ResourceVersion: cm.ResourceVersion,
		},
		Data: map[string]string{key: value},
	}, client.Merge)
}
