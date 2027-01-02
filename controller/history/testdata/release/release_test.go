package release_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	v1 "example.org/consumer/v1/operator"
	v2 "example.org/consumer/v2/operator"
	v3 "example.org/consumer/v3/operator"
	v5 "example.org/consumer/v5/operator"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metrics "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// Only the synchronous client is instrumented. Count attempted writes too.
type traffic struct {
	http.RoundTripper
	writes int
}

func (tr *traffic) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet {
		tr.writes++
	}
	return tr.RoundTripper.RoundTrip(req)
}

func release(name, events, digest string) *unstructured.Unstructured {
	u := v1.Object()
	u.SetNamespace("default")
	u.SetName(name)
	u.Object["spec"] = map[string]any{"events": events, "value": digest}
	return u
}

func installAdmission(t *testing.T, c client.Client, probe *unstructured.Unstructured) {
	t.Helper()
	ctx := t.Context()
	// The generated CRD alone permits a pre-populated log. Prove that
	// the additional installation contract, not the state machine, blocks it.
	must(t, c.Create(ctx, probe.DeepCopy(), client.DryRunAll))
	data, err := os.ReadFile("release/admission.yaml")
	must(t, err)
	decoder := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096)
	for range 2 {
		obj := &unstructured.Unstructured{}
		must(t, decoder.Decode(obj))
		must(t, c.Create(ctx, obj))
	}
	must(t, wait.PollUntilContextTimeout(ctx, 50*time.Millisecond, 15*time.Second, true, func(ctx context.Context) (bool, error) {
		err := c.Create(ctx, probe.DeepCopy(), client.DryRunAll)
		if err == nil {
			return false, nil
		}
		if strings.Contains(err.Error(), "a release starts without decisions") {
			return true, nil
		}
		return false, err
	}))
}

// After the compatibility gate, require both identity preservation and an
// actual admission change. A successful CRD update alone isn't sufficient.
func upgrade(t *testing.T, c client.Client, version string, obj *unstructured.Unstructured, code string) {
	t.Helper()
	ctx := t.Context()
	probe := obj.DeepCopy()
	events, _, err := unstructured.NestedString(probe.Object, "spec", "events")
	must(t, err)
	must(t, unstructured.SetNestedField(probe.Object, events+code, "spec", "events"))
	if err := c.Update(ctx, probe.DeepCopy(), client.DryRunAll); !apierrors.IsInvalid(err) {
		t.Fatalf("old schema on %s: %v", code, err)
	}
	data, err := os.ReadFile(version + "/crd.yaml")
	must(t, err)
	var desired, current unstructured.Unstructured
	must(t, json.Unmarshal(data, &desired))
	current.SetGroupVersionKind(desired.GroupVersionKind())
	must(t, c.Get(ctx, client.ObjectKeyFromObject(&desired), &current))
	uid := current.GetUID()
	current.Object["spec"] = desired.Object["spec"]
	must(t, c.Update(ctx, &current))
	if current.GetUID() != uid {
		t.Fatal("replaced CRD")
	}
	must(t, wait.PollUntilContextTimeout(ctx, 25*time.Millisecond, 10*time.Second, true, func(ctx context.Context) (bool, error) {
		err := c.Update(ctx, probe.DeepCopy(), client.DryRunAll)
		if apierrors.IsInvalid(err) {
			return false, nil
		}
		return err == nil, err
	}))
	t.Logf("%s: same CRD UID %s; %s rejected before and admitted after", version, uid, code)
}

func TestReleaseAPI(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("set KUBEBUILDER_ASSETS to run the API exercise")
	}
	env := &envtest.Environment{UseExistingCluster: new(false), CRDDirectoryPaths: []string{"v1/crd.yaml"}, ErrorIfCRDPathMissing: true}
	cfg, err := env.Start()
	if env.Config != nil {
		t.Cleanup(func() { must(t, env.Stop()) })
	}
	must(t, err)
	ctx := t.Context()
	transport, err := rest.TransportFor(cfg)
	must(t, err)
	tr := &traffic{RoundTripper: transport}
	c, err := client.New(cfg, client.Options{HTTPClient: &http.Client{Transport: tr, Timeout: 10 * time.Second}})
	must(t, err)
	digest := "sha256:" + strings.Repeat("a", 64)
	other := "sha256:" + strings.Repeat("b", 64)
	installAdmission(t, c, release("probe", "AP", digest))
	stable := release("stable", "", digest)
	hotfix := release("hotfix", "", other)
	thirdDigest := "sha256:" + strings.Repeat("c", 64)
	candidate := release("candidate", "", thirdDigest)
	if err := c.Create(ctx, release("invalid", "", "latest")); err == nil || !strings.Contains(err.Error(), "supply an artifact digest") {
		t.Fatalf("mutable tag accepted or unexpected error: %v", err)
	}
	all := []*unstructured.Unstructured{stable, hotfix, candidate}
	for _, obj := range all {
		must(t, c.Create(ctx, obj))
	}
	appendEvent := func(obj *unstructured.Unstructured, event string) {
		t.Helper()
		h, _, err := unstructured.NestedString(obj.Object, "spec", "events")
		must(t, err)
		must(t, unstructured.SetNestedField(obj.Object, h+event, "spec", "events"))
		must(t, c.Update(ctx, obj))
	}
	reject := func(obj *unstructured.Unstructured, events, value, reason string) {
		t.Helper()
		bad := obj.DeepCopy()
		bad.Object["spec"] = map[string]any{"events": events, "value": value}
		if err := c.Update(ctx, bad); err == nil || !strings.Contains(err.Error(), reason) {
			t.Fatalf("wanted %s on %s, got %v", reason, events, err)
		}
	}
	step := func(r reconcile.Reconciler, obj *unstructured.Unstructured, writes int) {
		t.Helper()
		tr.writes = 0
		result, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(obj)})
		must(t, err)
		if !result.IsZero() || tr.writes != writes {
			t.Fatalf("%s: result=%v writes=%d want %d", obj.GetName(), result, tr.writes, writes)
		}
	}
	unchanged := func(r reconcile.Reconciler) {
		t.Helper()
		for _, obj := range all {
			step(r, obj, 0)
			got := v1.Object()
			must(t, c.Get(ctx, client.ObjectKeyFromObject(obj), got))
			if got.GetUID() != obj.GetUID() || got.GetResourceVersion() != obj.GetResourceVersion() {
				t.Fatalf("updated parent %s", obj.GetName())
			}
		}
	}
	child := func(obj *unstructured.Unstructured, want string) *core.ConfigMap {
		t.Helper()
		cm := &core.ConfigMap{}
		err := c.Get(ctx, client.ObjectKeyFromObject(obj), cm)
		if want == "" && apierrors.IsNotFound(err) {
			return nil
		}
		must(t, err)
		if want == "" || cm.Data["artifact"] != want || !metav1.IsControlledBy(cm, obj) {
			t.Fatalf("%s: unexpected child or owner: %+v", obj.GetName(), cm)
		}
		return cm
	}
	first := &v1.Reconciler{Client: c}
	reject(stable, "AP", digest, "append one event")
	appendEvent(stable, "A")
	step(first, stable, 0)
	child(stable, "")
	reject(stable, "AP", other, "artifact is immutable")
	appendEvent(stable, "P")
	step(first, stable, 1)
	initial := child(stable, digest)
	reject(stable, "P", digest, "append-only")
	appendEvent(hotfix, "A")
	appendEvent(candidate, "P")
	unchanged(first)
	child(hotfix, "")
	child(candidate, "")
	t.Log("v1: no preloaded log, batch approval, digest substitution or truncation; A and P alone did not publish, AP delivered")

	gate(t, c, "v1", "v2", "", "")
	upgrade(t, c, "v2", hotfix, "R")
	second := &v2.Reconciler{Client: c}
	unchanged(second)
	appendEvent(hotfix, "R")
	appendEvent(hotfix, "P")
	step(second, hotfix, 0)
	child(hotfix, "")
	appendEvent(stable, "R")
	step(second, stable, 0)
	gate(t, c, "v2", "v1", "CODE_REMOVED", "R", "hotfix", "stable")
	gate(t, c, "v2", "v3", "", "")
	third := &v3.Reconciler{Client: c}
	unchanged(third)
	// Do not run the incompatible v4 on persisted releases.
	gate(t, c, "v3", "v4", "STATE_CHANGED", "APR", "stable")
	gate(t, c, "v3", "v5", "", "")
	upgrade(t, c, "v5", stable, "W")
	current := &v5.Reconciler{Client: c}
	unchanged(current)
	if child(stable, digest).ResourceVersion != initial.ResourceVersion {
		t.Fatal("upgrade rewrote the existing delivery")
	}
	appendEvent(stable, "W")
	step(current, stable, 0)
	if child(stable, digest).ResourceVersion != initial.ResourceVersion {
		t.Fatal("withdrawal must not recall an existing delivery")
	}
	gate(t, c, "v5", "v3", "CODE_REMOVED", "W", "stable")
	must(t, c.Delete(ctx, initial, client.Preconditions{UID: &initial.UID, ResourceVersion: &initial.ResourceVersion}))
	tr.writes = 0
	_, err = third.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(stable)})
	if err == nil || !strings.Contains(err.Error(), "unknown event code") || tr.writes != 0 {
		t.Fatalf("old reader: %v, writes=%d", err, tr.writes)
	}
	step(current, stable, 0)
	child(stable, "")
	appendEvent(stable, "P")
	step(current, stable, 0)
	child(stable, "")
	appendEvent(stable, "A")
	step(current, stable, 0)
	child(stable, "")
	t.Log("W retained the old receipt; after external removal W, WP and WPA did not recreate it; rollback reader failed without writes")
	appendEvent(stable, "P")
	t.Run("ColdStart", func(t *testing.T) {
		mgr, err := ctrl.NewManager(cfg, ctrl.Options{Metrics: metrics.Options{BindAddress: "0"}})
		must(t, err)
		must(t, (&v5.Reconciler{Client: mgr.GetClient()}).SetupWithManager(mgr))
		done := make(chan error, 1)
		go func() { done <- mgr.Start(t.Context()) }()
		t.Cleanup(func() {
			select {
			case err := <-done:
				must(t, err)
			case <-time.After(10 * time.Second):
				t.Fatal("manager did not stop")
			}
		})
		await := func() *core.ConfigMap {
			var cm core.ConfigMap
			must(t, wait.PollUntilContextTimeout(t.Context(), 25*time.Millisecond, 10*time.Second, true, func(ctx context.Context) (bool, error) {
				if err := c.Get(ctx, client.ObjectKeyFromObject(stable), &cm); err != nil {
					return false, client.IgnoreNotFound(err)
				}
				return cm.Data["artifact"] == digest, nil
			}))
			return &cm
		}
		cm := await()
		if cm.UID == initial.UID || !metav1.IsControlledBy(cm, stable) {
			t.Fatal("expected fresh delivery for the original release")
		}
		cm.Data["artifact"] = "drift"
		cm.Data["note"] = "preserve"
		must(t, c.Update(t.Context(), cm))
		fixed := await()
		if fixed.UID != cm.UID || fixed.Data["note"] != "preserve" {
			t.Fatal("repair replaced child or foreign data")
		}
	})
	for range 3 {
		unchanged(current)
	}
	child(stable, digest)
	child(hotfix, "")
	child(candidate, "")
	t.Log("APRWPAP: cold manager delivered and repaired drift; 3 releases x 3 stable passes with zero writes")

	// Even at the wire limit there must be room to stop a live release.
	for range 61 {
		appendEvent(candidate, "A")
	}
	appendEvent(candidate, "P")
	step(current, candidate, 1)
	h, _, err := unstructured.NestedString(candidate.Object, "spec", "events")
	must(t, err)
	reject(candidate, h+"P", thirdDigest, "reserve the final slot")
	appendEvent(candidate, "W")
	step(current, candidate, 0)
	if state, err := v5.Project(h + "W"); err != nil || state != v5.StateWaiting || len(h) != 63 {
		t.Fatalf("terminal withdrawal: %v %v", state, err)
	}
	delivered := child(candidate, thirdDigest)
	must(t, c.Delete(ctx, delivered, client.Preconditions{UID: &delivered.UID, ResourceVersion: &delivered.ResourceVersion}))
	step(current, candidate, 0)
	child(candidate, "")
	t.Log("63 events: delivery succeeded; 64th P denied, W admitted, no redelivery")
}
