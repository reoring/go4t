// Package finalizer protects a single external operation per namespaced UID.
// Register it only for obligations that Kubernetes garbage collection cannot
// discharge. One controller owns Name and one receiver owns the durable key.
package finalizer

//go:generate go run github.com/reoring/go4t/cmd/go4t check ./model
//go:generate go run github.com/reoring/go4t/cmd/go4t build --emit-go ./policy --package policy ./model/policy

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/reoring/go4t/controller/finalizer/policy"
	"github.com/reoring/go4t/controller/workflow"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const Name = "go4t.dev/external-operation"

// Provider progress and pending live inputs are not covered by the primary watch.
const pollInterval = time.Second

// Key is also used by the separate grant issuer. Neither the target nor the
// owner depends on a mutable spec, a credential, or a restart-local receipt.
func Key(uid types.UID) workflow.Key {
	return workflow.Key{Owner: uid, Target: "operation-" + string(uid)}
}

// Reconciler watches the primary, including metadata-only changes. Live is a
// read-only projection: Invalid waits for a primary edit, Pending for an
// external prerequisite and Eligible permits work. A read failure is an error.
// Provider must report authoritative state and fence delayed Apply on Close.
// Once Applied, a new intent (including a new grant for an already satisfied
// operation) must also enqueue the primary. The fixed point does not poll.
type Reconciler[P client.Object] struct {
	Client     client.Client
	NewPrimary func() P
	Provider   workflow.Provider
	Live       func(context.Context, client.Reader, P) (policy.Gate, error)
}

// SetupWithManager requires get/list/watch/patch on the primary. The manager's
// scope must retain deleting objects even after their live inputs disappear.
func (r *Reconciler[P]) SetupWithManager(mgr ctrl.Manager) error {
	if r.Client == nil || r.NewPrimary == nil || r.Provider == nil || r.Live == nil {
		return fmt.Errorf("finalizer requires Client, NewPrimary, Provider and Live")
	}
	return ctrl.NewControllerManagedBy(mgr).For(r.NewPrimary()).Complete(r)
}

// Reconcile executes one plan, never a retry of a previous patch or grant.
func (r *Reconciler[P]) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	p := r.NewPrimary()
	if err := r.Client.Get(ctx, req.NamespacedName, p); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	uid := p.GetUID()
	if req.Namespace == "" || req.Name == "" || client.ObjectKeyFromObject(p) != req.NamespacedName || uid == "" || p.GetResourceVersion() == "" {
		return ctrl.Result{}, fmt.Errorf("invalid namespaced primary identity or resourceVersion for %s", req.NamespacedName)
	}
	facts := policy.Facts{
		Deleting: !p.GetDeletionTimestamp().IsZero(), Held: controllerutil.ContainsFinalizer(p, Name),
		Gate: policy.GateUnread, Receipt: policy.ReceiptUnseen,
	}
	action := policy.Decide(facts)
	if action == policy.ActionReadLive {
		gate, err := r.Live(ctx, r.Client, p)
		if err != nil {
			return ctrl.Result{}, err
		}
		if gate != policy.GateInvalid && gate != policy.GatePending && gate != policy.GateEligible {
			return ctrl.Result{}, fmt.Errorf("invalid live gate %d", gate)
		}
		facts.Gate = gate
		action = policy.Decide(facts)
	}
	var key workflow.Key
	if action == policy.ActionReadProvider {
		key = Key(uid)
		state, err := r.Provider.Observe(ctx, key)
		if err != nil {
			return ctrl.Result{}, err
		}
		facts.Receipt, err = receipt(state)
		if err != nil {
			return ctrl.Result{}, err
		}
		action = policy.Decide(facts)
	}

	switch action {
	case policy.ActionNoop:
		return ctrl.Result{}, nil
	case policy.ActionWait:
		return ctrl.Result{RequeueAfter: pollInterval}, nil
	case policy.ActionProtect:
		controllerutil.AddFinalizer(p, Name)
		return ctrl.Result{}, patchFinalizers(ctx, r.Client, p)
	case policy.ActionRelease:
		controllerutil.RemoveFinalizer(p, Name)
		return ctrl.Result{}, patchFinalizers(ctx, r.Client, p)
	case policy.ActionApply:
		grant, err := r.Provider.Current(ctx, key)
		if err != nil {
			return liveResult(err)
		}
		if grant.Key != key {
			return ctrl.Result{}, fmt.Errorf("provider grant does not match the primary operation")
		}
		return liveResult(r.Provider.Apply(ctx, grant))
	case policy.ActionClose:
		if err := r.Provider.Close(ctx, key); err != nil {
			return ctrl.Result{}, err
		}
		// Even a successful reply is not a receipt.
		return ctrl.Result{RequeueAfter: pollInterval}, nil
	default:
		return ctrl.Result{}, fmt.Errorf("unexpected finalizer action %d", action)
	}
}

// An expired grant needs its issuer, not an immediate retry. Only live
// operations use this classification; cleanup never waits for a grant.
func liveResult(err error) (ctrl.Result, error) {
	retry := workflow.RetryFor(err, pollInterval)
	switch retry.Wake {
	case workflow.Timer:
		return ctrl.Result{RequeueAfter: retry.After}, nil
	case workflow.Terminal:
		return ctrl.Result{}, reconcile.TerminalError(retry.Reason)
	default:
		return ctrl.Result{}, retry.Err
	}
}

func receipt(state workflow.State) (policy.Receipt, error) {
	switch state {
	case workflow.Absent:
		return policy.ReceiptAbsent, nil
	case workflow.Granted:
		return policy.ReceiptGranted, nil
	case workflow.Applied:
		return policy.ReceiptApplied, nil
	case workflow.Revoked:
		return policy.ReceiptRevoked, nil
	case workflow.Closing:
		return policy.ReceiptClosing, nil
	case workflow.Closed:
		return policy.ReceiptClosed, nil
	default:
		return policy.ReceiptUnseen, fmt.Errorf("unknown provider state %d", state)
	}
}

// JSON Patch tests and the list edit are atomic. The RV protects siblings;
// the UID prevents an old receipt from releasing a same-name replacement.
func patchFinalizers(ctx context.Context, c client.Client, p client.Object) error {
	type op struct {
		Op    string `json:"op"`
		Path  string `json:"path"`
		Value any    `json:"value"`
	}
	body, err := json.Marshal([...]op{
		{"test", "/metadata/uid", p.GetUID()},
		{"test", "/metadata/resourceVersion", p.GetResourceVersion()},
		{"add", "/metadata/finalizers", p.GetFinalizers()},
	})
	if err != nil {
		return err
	}
	return c.Patch(ctx, p, client.RawPatch(types.JSONPatchType, body))
}
