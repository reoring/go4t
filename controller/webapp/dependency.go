package webapp

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Both the informer and Get must use the same metadata-only representation.
func secretMetadata() *metav1.PartialObjectMetadata {
	secret := &metav1.PartialObjectMetadata{}
	secret.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("Secret"))
	return secret
}

// A nil conditions projection is the Secret gate: identity alone, not a
// statement about the contents of the Secret or what a Pod will mount.
func observeDependency[T client.Object](ctx context.Context, c client.Reader, namespace string, ref Reference, object T, conditions func(T) []metav1.Condition) (Dependency, error) {
	key := client.ObjectKey{Namespace: namespace, Name: ref.Name}
	if err := c.Get(ctx, key, object); err != nil {
		if apierrors.IsNotFound(err) {
			return Missing, nil
		}
		return Unread, fmt.Errorf("get dependency %s: %w", key, err)
	}
	if client.ObjectKeyFromObject(object) != key {
		return Unread, fmt.Errorf("unexpected dependency identity for %s", key)
	}
	if object.GetUID() != ref.UID {
		return Replaced, nil
	}
	if !object.GetDeletionTimestamp().IsZero() {
		return Pending, nil
	}
	if conditions != nil {
		ready := meta.FindStatusCondition(conditions(object), "Ready")
		if ready == nil || ready.Status != metav1.ConditionTrue || ready.ObservedGeneration != object.GetGeneration() {
			return Pending, nil
		}
	}
	return Ready, nil
}
