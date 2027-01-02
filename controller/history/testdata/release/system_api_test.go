package release_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	v5 "example.org/consumer/v5/operator"
	"github.com/reoring/go4t/verify/reach"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

// Delay forwarding the real Create, not the parent read. The server sees
// both requests and the real result is returned to the generated operator.
type delayedCreate struct {
	client.Client
	before func()
}

func (d *delayedCreate) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	if _, ok := obj.(*core.ConfigMap); !ok || d.before == nil {
		return fmt.Errorf("unexpected create %T", obj)
	}
	d.before()
	d.before = nil
	return d.Client.Create(ctx, obj, opts...)
}

func replayRelease(t *testing.T, raw, installed reach.Report) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("set KUBEBUILDER_ASSETS to replay the discovered witnesses")
	}
	env := &envtest.Environment{UseExistingCluster: new(false), CRDDirectoryPaths: []string{"v5/crd.yaml"}, ErrorIfCRDPathMissing: true}
	cfg, err := env.Start()
	if env.Config != nil {
		t.Cleanup(func() { must(t, env.Stop()) })
	}
	must(t, err)
	c, err := client.New(cfg, client.Options{})
	must(t, err)
	ctx := t.Context()
	x, y := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
	codes := map[string]string{"Approve": "A", "Publish": "P", "Revoke": "R", "Withdraw": "W"}
	for _, probe := range []struct{ name, site, deny string }{
		{"swap", "wrongArtifact", ""}, {"full", "stranded", ""},
		{"bound", "wrongArtifact", "artifact is immutable"}, {"reserved", "stranded", "reserve the final slot"},
		{"late", "staleCommit", ""},
	} {
		if probe.name == "bound" {
			installAdmission(t, c, release("probe", "AP", x))
		}
		report := raw
		if probe.site == "staleCommit" {
			report = installed
		}
		path := report.Sites["unreachable "+probe.site].Witness.Events
		obj := release(probe.name, "", x)
		must(t, c.Create(ctx, obj))
		key := client.ObjectKeyFromObject(obj)
		history, value, approved := "", x, ""
		apply := func(event string) error {
			next, artifact := history, value
			if event == "Replace" {
				artifact = y
			} else if code, ok := codes[event]; ok {
				next += code
			} else {
				t.Fatalf("unexpected input %q", event)
			}
			changed := obj.DeepCopy()
			changed.Object["spec"] = map[string]any{"events": next, "value": artifact}
			if err := c.Update(ctx, changed); err != nil {
				return err
			}
			obj, history, value = changed, next, artifact
			if event == "Approve" {
				approved = value
			}
			return nil
		}
		at := slices.Index(path, "Observe")
		if at < 0 {
			at = len(path)
		}
		denied := false
		for _, event := range path[:at] {
			if err := apply(event); err != nil {
				if probe.deny == "" || !strings.Contains(err.Error(), probe.deny) {
					t.Fatalf("%s: %v", probe.name, err)
				}
				denied = true
				break
			}
		}
		if denied != (probe.deny != "") {
			t.Fatalf("%s denied=%v", probe.name, denied)
		}
		if probe.site == "stranded" {
			state, err := v5.Project(history)
			must(t, err)
			if denied {
				if len(history) != 63 {
					t.Fatalf("unexpected denial at %d", len(history))
				}
				must(t, apply("Withdraw"))
				state, err = v5.Project(history)
				must(t, err)
				if state != v5.StateWaiting {
					t.Fatalf("reserved withdrawal: %v", state)
				}
			} else if err := apply("Withdraw"); len(history) != 64 || state != v5.StateLive || !apierrors.IsInvalid(err) {
				t.Fatalf("not stranded: %q %v %v", history, state, err)
			}
		} else if !denied {
			if len(path) < at+3 || path[at+1] != "Send" || path[len(path)-1] != "Commit" {
				t.Fatalf("unexpected create trace: %v", path)
			}
			d := &delayedCreate{Client: c, before: func() {
				for _, e := range path[at+2 : len(path)-1] {
					must(t, apply(e))
				}
				if err := c.Get(ctx, key, &core.ConfigMap{}); !apierrors.IsNotFound(err) {
					t.Fatalf("expected no child before commit: %v", err)
				}
			}}
			_, err := (&v5.Reconciler{Client: d}).Reconcile(ctx, ctrl.Request{NamespacedName: key})
			must(t, err)
			cm := &core.ConfigMap{}
			must(t, c.Get(ctx, key, cm))
			if d.before != nil || cm.Data["artifact"] != value {
				t.Fatalf("%s did not commit the payload", probe.name)
			}
			if probe.site == "wrongArtifact" && (approved != x || value != y) {
				t.Fatal("expected approval X, delivery Y")
			}
			if probe.site == "staleCommit" {
				state, err := v5.Project(history)
				must(t, err)
				if state != v5.StateWaiting || !strings.HasSuffix(history, "W") {
					t.Fatalf("commit was not after withdrawal: %s", history)
				}
			}
		}
		current := v5.Object()
		must(t, c.Get(ctx, key, current))
		got, _, err := unstructured.NestedString(current.Object, "spec", "events")
		must(t, err)
		artifact, _, err := unstructured.NestedString(current.Object, "spec", "value")
		must(t, err)
		if got != history || artifact != value || current.GetUID() != obj.GetUID() {
			t.Fatal("API state disagrees with witness replay")
		}
		t.Logf("%s: %s history=%s denied=%v", probe.name, probe.site, history, denied)
	}
}
