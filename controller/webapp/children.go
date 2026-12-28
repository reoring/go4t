package webapp

import (
	"context"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Children retains the effects bound to one complete observation. Only its
// classified facts, not the objects or their versions, enter the planner.
type Children struct {
	configMap, deployment, service projection
	available, attempted           bool
}

// ObserveChildren reads each kind even if an earlier child is absent: a later
// occupant can block maintenance of the entire graph.
func ObserveChildren(ctx context.Context, c client.Client, t Target) (*Children, error) {
	owner := t.Owner
	if t.Key.Namespace == "" || t.Key.Name == "" || owner.Name != t.Key.Name ||
		owner.UID == "" || owner.Kind == "" || owner.APIVersion == "" || owner.Controller == nil || !*owner.Controller {
		return nil, fmt.Errorf("invalid child owner for %s", t.Key)
	}
	cm, err := getChild(ctx, c, t.Key, &corev1.ConfigMap{})
	if err != nil {
		return nil, err
	}
	d, err := getChild(ctx, c, t.Key, &appsv1.Deployment{})
	if err != nil {
		return nil, err
	}
	s, err := getChild(ctx, c, t.Key, &corev1.Service{})
	if err != nil {
		return nil, err
	}

	config, digest := projectConfigMap(t, cm)
	children := &Children{
		configMap:  config,
		deployment: projectDeployment(t, d, digest),
		service:    projectService(t, s),
	}
	children.available = config.state == Current && children.deployment.state == Current &&
		children.service.state == Current && rolledOut(d, t.Spec.Replicas)
	return children, nil
}

func getChild[T client.Object](ctx context.Context, c client.Client, key client.ObjectKey, obj T) (T, error) {
	var absent T
	if err := c.Get(ctx, key, obj); err != nil {
		if apierrors.IsNotFound(err) {
			return absent, nil
		}
		return absent, fmt.Errorf("get %T %s: %w", obj, key, err)
	}
	if client.ObjectKeyFromObject(obj) != key {
		return absent, fmt.Errorf("unexpected %T identity for %s", obj, key)
	}
	return obj, nil
}

// Classify fills just the child inputs of the current pass.
func (ch *Children) Classify(f *Facts) {
	f.ConfigMap, f.Deployment, f.Service = ch.configMap.state, ch.deployment.state, ch.service.state
	f.Available = ch.available
}

// Apply executes the selected effect, never a substitute or an in-place
// retry. A new observation is required even after an ambiguous write failure.
func (ch *Children) Apply(ctx context.Context, c client.Client, action Action) error {
	var p *projection
	switch action {
	case Noop:
		return nil
	case SyncConfigMap:
		p = &ch.configMap
	case SyncDeployment:
		if ch.configMap.state != Current {
			return fmt.Errorf("cannot sync Deployment without a current ConfigMap")
		}
		p = &ch.deployment
	case SyncService:
		p = &ch.service
	default:
		return fmt.Errorf("unknown child action %d", action)
	}
	if ch.attempted {
		return fmt.Errorf("child snapshot already used")
	}
	for _, state := range [...]Child{ch.configMap.state, ch.deployment.state, ch.service.state} {
		if state == Blocked || state == Terminating || state == Unseen {
			return fmt.Errorf("child action %d requires an unblocked observation", action)
		}
	}
	if p.state == Current {
		return nil
	}
	ch.attempted = true
	return p.apply(ctx, c)
}
