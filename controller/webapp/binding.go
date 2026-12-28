package webapp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/validate/content"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Reconcile interprets one plan against one primary snapshot. The planner
// requests observations; only the terminal decision can authorize a write.
func (b Binding[P, D]) Reconcile(ctx context.Context, c client.Client, req ctrl.Request) (ctrl.Result, error) {
	primary := b.NewPrimary()
	if err := c.Get(ctx, req.NamespacedName, primary); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !primary.GetDeletionTimestamp().IsZero() {
		// This profile delegates cleanup to GC. Even projecting an invalid or
		// suspended live spec is unnecessary on the deletion path.
		if d := b.Decide(Facts{Deleting: true}); d.Action != Noop || d.Reason != "" {
			return ctrl.Result{}, fmt.Errorf("unexpected plan for deleting primary %s", req.NamespacedName)
		}
		return ctrl.Result{}, nil
	}
	if req.Namespace == "" || client.ObjectKeyFromObject(primary) != req.NamespacedName || primary.GetUID() == "" || primary.GetResourceVersion() == "" {
		return ctrl.Result{}, fmt.Errorf("invalid namespaced primary identity for %s", req.NamespacedName)
	}

	spec := b.Project(primary)
	facts := Facts{Valid: validInputs(primary, spec), Suspended: spec.Suspended}
	plan, children, err := b.observe(ctx, c, primary, spec, &facts)
	if err != nil {
		return ctrl.Result{}, err
	}
	conditions := b.Conditions(primary)
	before := len(*conditions)
	facts.StatusChanged = meta.SetStatusCondition(conditions, metav1.Condition{
		Type: "Ready", Status: plan.Status, Reason: plan.Reason, ObservedGeneration: primary.GetGeneration(),
	})
	decision := b.Decide(facts)
	if decision.Status != plan.Status || decision.Reason != plan.Reason || (decision.Action == Publish) != facts.StatusChanged {
		return ctrl.Result{}, fmt.Errorf("inconsistent status plan for %s", req.NamespacedName)
	}
	switch decision.Action {
	case Noop:
		return ctrl.Result{}, nil
	case Publish:
		if err := b.publish(ctx, c, primary, before); err != nil {
			return ctrl.Result{}, fmt.Errorf("publish Ready for %s: %w", req.NamespacedName, err)
		}
		// A one-shot wake also makes progress if the status event coalesces.
		return ctrl.Result{RequeueAfter: time.Second}, nil
	case SyncConfigMap, SyncDeployment, SyncService:
		if children == nil {
			return ctrl.Result{}, fmt.Errorf("child action %d without observations", decision.Action)
		}
		return ctrl.Result{}, children.Apply(ctx, c, decision.Action)
	default:
		return ctrl.Result{}, fmt.Errorf("unexpected terminal action %d", decision.Action)
	}
}

func validInputs(primary client.Object, spec Spec) bool {
	validRef := func(ref Reference) bool {
		return len(content.IsDNS1123Subdomain(ref.Name)) == 0 && ref.UID != ""
	}
	// The primary name is also the Service name and the UID is a selector.
	return len(validation.IsDNS1035Label(primary.GetName())) == 0 && len(content.IsLabelValue(string(primary.GetUID()))) == 0 &&
		validRef(spec.Database) && validRef(spec.Secret) && strings.TrimSpace(spec.Image) != "" &&
		spec.Replicas > 0 && len(validation.IsValidPortNum(int(spec.Port))) == 0
}

// The ordered read slots are single-use. Missing and pending are observations,
// not reasons for the executor to short-circuit the planner's next request.
func (b Binding[P, D]) observe(ctx context.Context, c client.Client, primary P, spec Spec, facts *Facts) (Decision, *Children, error) {
	var children *Children
	var err error
	plan := b.Decide(*facts)
	if plan.Action == ReadDatabase && facts.Valid && !facts.Suspended {
		facts.Database, err = observeDependency(ctx, c, primary.GetNamespace(), spec.Database, b.NewDatabase(), b.DatabaseConditions)
		if err != nil {
			return Decision{}, nil, err
		}
		plan = b.Decide(*facts)
	}
	if plan.Action == ReadSecret && facts.Database != Unread {
		facts.Secret, err = observeDependency(ctx, c, primary.GetNamespace(), spec.Secret, secretMetadata(), nil)
		if err != nil {
			return Decision{}, nil, err
		}
		plan = b.Decide(*facts)
	}
	if plan.Action == ReadChildren && facts.Database == Ready && facts.Secret == Ready {
		gvk, err := c.GroupVersionKindFor(primary)
		if err != nil {
			return Decision{}, nil, fmt.Errorf("resolve primary kind: %w", err)
		}
		target := Target{
			Key: client.ObjectKeyFromObject(primary), Spec: spec,
			Owner: metav1.OwnerReference{
				APIVersion: gvk.GroupVersion().String(), Kind: gvk.Kind,
				Name: primary.GetName(), UID: primary.GetUID(), Controller: new(true),
			},
		}
		children, err = ObserveChildren(ctx, c, target)
		if err != nil {
			return Decision{}, nil, err
		}
		children.Classify(facts)
		plan = b.Decide(*facts)
	}
	if plan.Reason == "" {
		return Decision{}, nil, fmt.Errorf("incomplete observation plan: action %d", plan.Action)
	}
	return plan, children, nil
}
