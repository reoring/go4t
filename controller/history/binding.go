package history

import (
	"context"
	"fmt"

	owned "github.com/reoring/go4t/controller/ownedconfigmap"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// Replay reconstructs the state from the entire history, using the generated
// single-byte alphabet and checked transition function.
func Replay[S, E any](events string, initial S, codes map[byte]E, step func(S, E) S) (S, error) {
	var zero S
	if len(events) > 64 {
		return zero, fmt.Errorf("event history exceeds 64 codes")
	}
	state := initial
	for i := range len(events) {
		event, ok := codes[events[i]]
		if !ok {
			return zero, fmt.Errorf("unknown event code %q at index %d", events[i], i)
		}
		state = step(state, event)
	}
	return state, nil
}

// SetupWithManager watches the primary and, only for the ConfigMap sink,
// changes to the same-name child (including a foreign occupant).
func (b Binding) SetupWithManager(mgr ctrl.Manager, r reconcile.Reconciler) error {
	if b.Child != nil {
		return b.configMap().SetupWithManager(mgr, r)
	}
	return ctrl.NewControllerManagedBy(mgr).For(b.New()).Complete(r)
}

// Reconcile projects the current primary snapshot into exactly one sink.
func (b Binding) Reconcile(ctx context.Context, c client.Client, req ctrl.Request) (ctrl.Result, error) {
	if b.Child != nil {
		return b.configMap().ReconcileWithProjection(ctx, c, req, b.projectConfigMap)
	}
	primary := b.New()
	wantKind := primary.GroupVersionKind()
	if err := c.Get(ctx, req.NamespacedName, primary); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !primary.GetDeletionTimestamp().IsZero() {
		return ctrl.Result{}, nil
	}
	if req.Namespace == "" || client.ObjectKeyFromObject(primary) != req.NamespacedName || primary.GetUID() == "" || primary.GroupVersionKind() != wantKind {
		return ctrl.Result{}, fmt.Errorf("invalid namespaced primary identity for %s", req.NamespacedName)
	}
	want, err := b.phase(primary)
	if err != nil {
		return ctrl.Result{}, err
	}
	current, found, err := unstructured.NestedString(primary.Object, "status", "phase")
	if err != nil || (found && current == want) {
		return ctrl.Result{}, err
	}
	if err := unstructured.SetNestedField(primary.Object, want, "status", "phase"); err != nil {
		return ctrl.Result{}, err
	}
	// Carry the observed UID, resourceVersion and unrelated status fields
	// through the update. An intervening append or replacement must conflict.
	return ctrl.Result{}, c.Status().Update(ctx, primary)
}

func (b Binding) phase(primary *unstructured.Unstructured) (string, error) {
	if primary.GetName() == "" || primary.GetResourceVersion() == "" {
		return "", fmt.Errorf("missing primary name or resourceVersion")
	}
	events, found, err := unstructured.NestedString(primary.Object, "spec", "events")
	if err != nil || !found {
		return "", fmt.Errorf("missing or malformed spec.events")
	}
	return b.Phase(events)
}

func (b Binding) configMap() owned.Binding[*unstructured.Unstructured] {
	return owned.Binding[*unstructured.Unstructured]{New: b.New, DataKey: b.Child.Key, Decide: b.Child.Decide}
}

func (b Binding) projectConfigMap(primary *unstructured.Unstructured) (bool, string, error) {
	phase, err := b.phase(primary)
	if err != nil {
		return false, "", err
	}
	value, found, err := unstructured.NestedString(primary.Object, "spec", "value")
	if err != nil || !found {
		return false, "", fmt.Errorf("missing or malformed spec.value")
	}
	return phase == b.Child.When, value, nil
}
