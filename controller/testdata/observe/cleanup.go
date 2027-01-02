// Package observe demonstrates retiring a ConfigMap when its owner pauses.
package observe

import (
	"context"

	v1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func retire(ctx context.Context, cl client.Client, obj *v1.ConfigMap) error {
	pre := client.Preconditions{UID: &obj.UID, ResourceVersion: &obj.ResourceVersion}
	return cl.Delete(ctx, obj, pre)
}

func reconcile(ctx context.Context, cl client.Client, paused bool, key client.ObjectKey) error {
	var obj v1.ConfigMap
	if err := cl.Get(ctx, key, &obj); err != nil {
		return err
	}
	if paused || obj.Data["state"] == "expired" {
		return retire(ctx, cl, &obj)
	}
	return nil
}
