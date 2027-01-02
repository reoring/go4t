package consumer_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	old "example.org/consumer/publication/operator"
	next "example.org/consumer/revocable/operator"
	swapped "example.org/consumer/swapped/operator"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestSameSchemaDifferentMeaning(t *testing.T) {
	before, err := os.ReadFile("publication/crd.yaml")
	must(t, err)
	after, err := os.ReadFile("swapped/crd.yaml")
	must(t, err)
	first, err := old.Project("AP")
	must(t, err)
	second, err := swapped.Project("AP")
	must(t, err)
	if !bytes.Equal(before, after) || first != old.StateLive || second != swapped.StateApproved {
		t.Fatalf("expected same schema and different AP results: %v -> %v", first, second)
	}
	t.Logf("same CRD, AP: %s -> %s", first, second)
}

func TestRevocableProjection(t *testing.T) {
	for events, want := range map[string]next.State{"ARP": next.StateWaiting, "ARAP": next.StateLive} {
		got, err := next.Project(events)
		must(t, err)
		if got != want {
			t.Fatalf("Project(%q) = %s, want %s", events, got, want)
		}
	}
}

func testPublicationUpgrade(t *testing.T, c client.Client, requests *traffic) {
	ctx := t.Context()
	obj := old.Object()
	obj.SetNamespace("default")
	obj.SetName("upgrade")
	obj.Object["spec"] = map[string]any{"events": "A"}
	must(t, c.Create(ctx, obj))
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(obj)}
	read := func(history, want string) *unstructured.Unstructured {
		t.Helper()
		got := next.Object()
		must(t, c.Get(ctx, req.NamespacedName, got))
		events, _, err := unstructured.NestedString(got.Object, "spec", "events")
		must(t, err)
		phase, _, err := unstructured.NestedString(got.Object, "status", "phase")
		must(t, err)
		if got.GetUID() != obj.GetUID() || events != history || phase != want {
			t.Fatalf("got UID=%s events=%q phase=%q, want %s %q %q", got.GetUID(), events, phase, obj.GetUID(), history, want)
		}
		return got
	}
	save := func(path string, snapshot *unstructured.Unstructured) {
		t.Helper()
		data, err := snapshot.MarshalJSON()
		must(t, err)
		must(t, os.WriteFile(path, data, 0o600))
	}

	previous := &old.Reconciler{Client: c}
	_, err := previous.Reconcile(ctx, req)
	must(t, err)
	probe := read("A", "Approved")
	save("before.json", probe)
	rv := probe.GetResourceVersion()
	must(t, unstructured.SetNestedField(probe.Object, "AR", "spec", "events"))
	if err := c.Update(ctx, probe, client.DryRunAll); !apierrors.IsInvalid(err) {
		t.Fatalf("old schema: appending R returned %v, want Invalid", err)
	}

	// Replace only the spec of the installed CRD, not the CRD or its objects.
	data, err := os.ReadFile("revocable/crd.yaml")
	must(t, err)
	var desired, installed unstructured.Unstructured
	must(t, json.Unmarshal(data, &desired))
	installed.SetGroupVersionKind(desired.GroupVersionKind())
	must(t, c.Get(ctx, client.ObjectKeyFromObject(&desired), &installed))
	crdUID := installed.GetUID()
	installed.Object["spec"] = desired.Object["spec"]
	must(t, c.Update(ctx, &installed))
	if installed.GetUID() != crdUID {
		t.Fatal("Publication CRD was replaced")
	}
	// Admission can still be using the old schema after the update returns.
	must(t, wait.PollUntilContextTimeout(ctx, 25*time.Millisecond, 10*time.Second, true, func(ctx context.Context) (bool, error) {
		err := c.Update(ctx, probe, client.DryRunAll)
		if apierrors.IsInvalid(err) {
			return false, nil
		}
		return err == nil, err
	}))

	upgraded := &next.Reconciler{Client: c}
	requests.writes = requests.writes[:0]
	_, err = upgraded.Reconcile(ctx, req)
	must(t, err)
	current := read("A", "Approved")
	if current.GetResourceVersion() != rv || len(requests.writes) != 0 {
		t.Fatalf("upgrade changed the old publication: version %s -> %s, writes=%v", rv, current.GetResourceVersion(), requests.writes)
	}
	must(t, unstructured.SetNestedField(current.Object, "AR", "spec", "events"))
	must(t, c.Update(ctx, current))
	_, err = upgraded.Reconcile(ctx, req)
	must(t, err)
	save("after.json", read("AR", "Waiting"))

	_, projectionErr := old.Project("AR")
	if projectionErr == nil {
		t.Fatal("old projector accepted Revoke")
	}
	requests.writes = requests.writes[:0]
	_, err = previous.Reconcile(ctx, req)
	if err == nil || !strings.Contains(err.Error(), projectionErr.Error()) || len(requests.writes) != 0 {
		t.Fatalf("old reader on AR: error=%v writes=%v, want %v and no writes", err, requests.writes, projectionErr)
	}
	t.Log("in-place upgrade preserved A; AR revoked approval and blocked rollback without writes")
}
