package webapp

import (
	"context"
	"testing"
	"time"

	"github.com/reoring/go4t/controller/example/api"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func statusPlan(f Facts) Decision {
	d := Decision{Action: Noop, Reason: "Suspended", Status: metav1.ConditionUnknown}
	if f.StatusChanged {
		d.Action = Publish
	}
	return d
}

func TestReadyConditionPublication(t *testing.T) {
	previous := metav1.NewTime(time.Unix(42, 0))
	other := metav1.Condition{Type: "Audited", Status: metav1.ConditionTrue, LastTransitionTime: previous, Reason: "Checked", Message: "keep"}
	for _, tc := range []struct {
		name       string
		status     metav1.ConditionStatus
		reason     string
		generation int64
		write      bool
	}{
		{"append", "", "", 0, true},
		{"reason", metav1.ConditionUnknown, "Starting", 3, true},
		{"generation", metav1.ConditionUnknown, "Suspended", 2, true},
		{"transition", metav1.ConditionTrue, "Synchronized", 3, true},
		{"unchanged", metav1.ConditionUnknown, "Suspended", 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := lifecycleApp()
			app.Spec.Suspended = true
			app.Status.Conditions = []metav1.Condition{other}
			if tc.status != "" {
				app.Status.Conditions = append(app.Status.Conditions, metav1.Condition{
					Type: "Ready", Status: tc.status, Reason: tc.reason, ObservedGeneration: tc.generation, LastTransitionTime: previous,
				})
			}
			c := lifecycleClient(t, app).Build()
			b := lifecycleBinding(statusPlan)
			req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(app)}
			result, err := b.Reconcile(t.Context(), c, req)
			if err != nil || (result.RequeueAfter > 0) != tc.write {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			got := &api.WebApplication{}
			if err := c.Get(t.Context(), req.NamespacedName, got); err != nil {
				t.Fatal(err)
			}
			if (got.ResourceVersion != app.ResourceVersion) != tc.write || len(got.Status.Conditions) != 2 || got.Status.Conditions[0] != other {
				t.Fatalf("unexpected write or sibling change: rv=%s conditions=%+v", got.ResourceVersion, got.Status.Conditions)
			}
			ready := meta.FindStatusCondition(got.Status.Conditions, "Ready")
			if ready == nil || ready.Reason != "Suspended" || ready.Status != metav1.ConditionUnknown || ready.ObservedGeneration != app.Generation ||
				ready.LastTransitionTime.IsZero() || ready.LastTransitionTime.Equal(&previous) != (tc.status == ready.Status) {
				t.Fatalf("unexpected Ready condition: %+v", ready)
			}
		})
	}
}

func TestReadyRejectsStalePrimary(t *testing.T) {
	for _, replacement := range []bool{false, true} {
		stale := lifecycleApp()
		stale.Spec.Suspended = true
		live := stale.DeepCopyObject().(*api.WebApplication)
		if replacement {
			live.UID = "new-owner" // Same RV, so only the UID test can reject it.
		} else {
			live.ResourceVersion = "16"
			live.Generation++
		}
		live.Status.Conditions = []metav1.Condition{{Type: "Audited", Reason: "Newer"}}
		server := lifecycleClient(t, live).Build()
		cache := lifecycleClient(t, stale).Build()
		patches := 0
		c := interceptor.NewClient(server, interceptor.Funcs{
			Get: func(ctx context.Context, _ client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				return cache.Get(ctx, key, obj, opts...)
			},
			SubResourcePatch: func(ctx context.Context, c client.Client, sub string, obj client.Object, patch client.Patch, opts ...client.SubResourcePatchOption) error {
				patches++
				return c.SubResource(sub).Patch(ctx, obj, patch, opts...)
			},
		})
		key := client.ObjectKeyFromObject(stale)
		result, err := lifecycleBinding(statusPlan).Reconcile(t.Context(), c, ctrl.Request{NamespacedName: key})
		if err == nil || !result.IsZero() || patches != 1 {
			t.Fatalf("replacement=%t result=%+v err=%v patches=%d", replacement, result, err, patches)
		}
		got := &api.WebApplication{}
		if err := server.Get(t.Context(), key, got); err != nil {
			t.Fatal(err)
		}
		if got.ResourceVersion != live.ResourceVersion || len(got.Status.Conditions) != 1 || got.Status.Conditions[0].Reason != "Newer" {
			t.Fatalf("stale observation overwrote current status: %+v", got.Status)
		}
	}
}
