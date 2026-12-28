package example_test

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reoring/go4t/controller/example/api"
	"github.com/reoring/go4t/controller/example/web"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	ext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	ownerLabel = "go4t.dev/owner"
	digestKey  = "go4t.dev/config-digest"
)

func webCRDs() []*ext.CustomResourceDefinition {
	ref := ext.JSONSchemaProps{
		Type: "object", Required: []string{"name", "uid"},
		Properties: map[string]ext.JSONSchemaProps{"name": {Type: "string"}, "uid": {Type: "string"}},
	}
	status := ext.JSONSchemaProps{Type: "object", Properties: map[string]ext.JSONSchemaProps{
		"external": {Type: "string"}, // deliberately absent from the Go type
		"conditions": {
			Type: "array", XListType: new("map"), XListMapKeys: []string{"type"},
			Items: &ext.JSONSchemaPropsOrArray{Schema: &ext.JSONSchemaProps{
				Type: "object", Required: []string{"type", "status", "reason", "message", "lastTransitionTime"},
				Properties: map[string]ext.JSONSchemaProps{
					"type": {Type: "string"}, "status": {Type: "string"}, "reason": {Type: "string"}, "message": {Type: "string"},
					"lastTransitionTime": {Type: "string", Format: "date-time"}, "observedGeneration": {Type: "integer", Format: "int64"},
				},
			}},
		},
	}}
	app := exampleCRD("WebApplication", ext.JSONSchemaProps{
		Type: "object", Required: []string{"spec"},
		Properties: map[string]ext.JSONSchemaProps{
			"status": status,
			"spec": {
				Type: "object", Required: []string{"suspended", "databaseRef", "secretRef", "image", "config", "replicas", "port"},
				Properties: map[string]ext.JSONSchemaProps{
					"suspended": {Type: "boolean"}, "databaseRef": ref, "secretRef": ref,
					"image": {Type: "string"}, "config": {Type: "string"},
					"replicas": {Type: "integer", Format: "int32"}, "port": {Type: "integer", Format: "int32"},
				},
			},
		},
	})
	db := exampleCRD("Database", ext.JSONSchemaProps{Type: "object", Properties: map[string]ext.JSONSchemaProps{"status": status}})
	for _, crd := range []*ext.CustomResourceDefinition{app, db} {
		crd.Spec.Versions[0].Subresources = &ext.CustomResourceSubresources{Status: &ext.CustomResourceSubresourceStatus{}}
	}
	return []*ext.CustomResourceDefinition{app, db}
}

func createDatabase(t *testing.T, c client.Client, ns, name string) *api.Database {
	t.Helper()
	db := &api.Database{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}}
	must(t, c.Create(t.Context(), db))
	return db
}

func reportDatabaseReady(t *testing.T, c client.Client, db *api.Database, generation int64) {
	t.Helper()
	before := db.Generation
	meta.SetStatusCondition(&db.Status.Conditions, metav1.Condition{
		Type: "Ready", Status: metav1.ConditionTrue, Reason: "Serving", ObservedGeneration: generation,
	})
	must(t, c.Status().Update(t.Context(), db))
	if db.Generation != before {
		t.Fatal("Database status update changed generation")
	}
}

func createSecret(t *testing.T, c client.Client, ns, name string) *corev1.Secret {
	t.Helper()
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}}
	must(t, c.Create(t.Context(), secret))
	return secret
}

func reference(obj client.Object) api.Reference {
	return api.Reference{Name: obj.GetName(), UID: obj.GetUID()}
}

func createWebApplication(t *testing.T, c client.Client, db *api.Database, secret *corev1.Secret) *api.WebApplication {
	t.Helper()
	app := &api.WebApplication{
		ObjectMeta: metav1.ObjectMeta{Namespace: db.Namespace, Name: "web"},
		Spec: api.WebApplicationSpec{
			DatabaseRef: reference(db), SecretRef: reference(secret),
			Image: "localhost:5099/library/memcached:1.6.38-alpine", Config: "version=1\n", Replicas: 1, Port: 11211,
		},
	}
	must(t, c.Create(t.Context(), app))
	return app
}

// Only the controller uses this transport. Count HTTP writes separately from
// client calls, and check content negotiation even on informer lists/watches.
type webTraffic struct {
	writes, deletes, metadata atomic.Int32
	fullSecret                atomic.Bool
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func (w *webTraffic) config(cfg *rest.Config) *rest.Config {
	cfg = rest.CopyConfig(cfg)
	cfg.Wrap(func(next http.RoundTripper) http.RoundTripper {
		return roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/secrets") || strings.Contains(req.URL.Path, "/secrets/") {
				if strings.Contains(req.Header.Get("Accept"), "as=PartialObjectMetadata") {
					w.metadata.Add(1)
				} else {
					w.fullSecret.Store(true)
				}
			}
			switch req.Method {
			case http.MethodDelete:
				w.deletes.Add(1)
				fallthrough
			case http.MethodPost, http.MethodPut, http.MethodPatch:
				w.writes.Add(1)
			}
			return next.RoundTrip(req)
		})
	})
	return cfg
}

func (w *webTraffic) check(t *testing.T) {
	t.Helper()
	if w.metadata.Load() == 0 || w.fullSecret.Load() {
		t.Fatalf("Secret metadata requests = %d, full requests seen = %t", w.metadata.Load(), w.fullSecret.Load())
	}
	if n := w.deletes.Load(); n != 0 {
		t.Fatalf("controller sent %d DELETE requests", n)
	}
}

func startWebManager(t *testing.T, cfg *rest.Config, c client.Client, namespace string) (*recorder, *webTraffic) {
	t.Helper()
	traffic := new(webTraffic)
	opts := managerOptions(c, namespace)
	// envtest and Kind can run in the same test binary, in separate managers.
	opts.Controller.SkipNameValidation = new(true)
	mgr, err := ctrl.NewManager(traffic.config(cfg), opts)
	must(t, err)
	r := &recorder{Client: mgr.GetClient()}
	must(t, (&web.Reconciler{Client: r}).SetupWithManager(mgr))
	startManager(t, mgr)
	return r, traffic
}

func readyIs(app *api.WebApplication, status metav1.ConditionStatus, reason string) bool {
	ready := meta.FindStatusCondition(app.Status.Conditions, "Ready")
	return ready != nil && ready.Status == status && ready.Reason == reason && ready.ObservedGeneration == app.Generation
}

// Require the live status and a cache observation of its exact version. A
// later dependency-only change must wake the controller without a manual pass.
func awaitWeb(t *testing.T, c client.Reader, r *recorder, app *api.WebApplication, status metav1.ConditionStatus, reason string) {
	t.Helper()
	key := client.ObjectKeyFromObject(app)
	err := wait.PollUntilContextTimeout(t.Context(), 100*time.Millisecond, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		if err := c.Get(ctx, key, app); err != nil {
			return false, err
		}
		return readyIs(app, status, reason) && r.webRV.Load() == app.ResourceVersion, nil
	})
	if err != nil {
		t.Fatalf("waiting for %s Ready=%s/%s at generation %d: %v; conditions %+v, observed version %v", key, status, reason, app.Generation, err, app.Status.Conditions, r.webRV.Load())
	}
}

func quietWeb(t *testing.T, r *recorder, traffic *webTraffic) {
	t.Helper()
	writes := traffic.writes.Load()
	// Drain Publish's one-second safety wake. Otherwise it could mask a
	// missing dependency watch when the next event is injected.
	quietFor(t, r, r.creates.Load(), r.patches.Load(), 1100*time.Millisecond)
	if n := traffic.writes.Load() - writes; n != 0 {
		t.Fatalf("controller issued %d HTTP writes at a fixed point", n)
	}
	traffic.check(t)
}

func webChildren(t *testing.T, c client.Reader, app *api.WebApplication) (*corev1.ConfigMap, *appsv1.Deployment, *corev1.Service) {
	t.Helper()
	cm := childOf(t, c, app, "WebApplication", "app.conf", app.Spec.Config)
	d, svc := &appsv1.Deployment{}, &corev1.Service{}
	for _, obj := range []client.Object{d, svc} {
		must(t, c.Get(t.Context(), client.ObjectKeyFromObject(app), obj))
		if !metav1.IsControlledBy(obj, app) {
			t.Fatalf("%T not controlled by WebApplication UID %s", obj, app.UID)
		}
	}
	pod := d.Spec.Template
	uid := string(app.UID)
	if d.Spec.Selector == nil || len(d.Spec.Selector.MatchLabels) != 1 || len(d.Spec.Selector.MatchExpressions) != 0 ||
		d.Spec.Selector.MatchLabels[ownerLabel] != uid || pod.Labels[ownerLabel] != uid ||
		pod.Annotations[digestKey] == "" || len(svc.Spec.Selector) != 1 || svc.Spec.Selector[ownerLabel] != uid {
		t.Fatal("inconsistent Deployment selector, pod template digest/labels or Service selector")
	}
	if d.Spec.Replicas == nil || *d.Spec.Replicas != app.Spec.Replicas || svc.Spec.Type != corev1.ServiceTypeClusterIP || !hasWebPort(svc, app.Spec.Port) {
		t.Fatal("incorrect replica count or Service routing")
	}
	for _, container := range pod.Spec.Containers {
		if container.Name == "app" && container.Image == app.Spec.Image {
			checkMountedInputs(t, app, pod.Spec.Volumes, container.VolumeMounts)
			for _, port := range container.Ports {
				if port.Name == "http" && port.Protocol == corev1.ProtocolTCP && port.ContainerPort == app.Spec.Port {
					return cm, d, svc
				}
			}
		}
	}
	t.Fatal("missing app container with desired image and named TCP port")
	return nil, nil, nil
}

func checkMountedInputs(t *testing.T, app *api.WebApplication, volumes []corev1.Volume, mounts []corev1.VolumeMount) {
	t.Helper()
	var config, secret bool
	for _, mount := range mounts {
		if !mount.ReadOnly {
			continue
		}
		for i := range volumes {
			v := &volumes[i]
			if v.Name != mount.Name {
				continue
			}
			if cm := v.ConfigMap; cm != nil && cm.Name == app.Name && len(cm.Items) == 1 && cm.Items[0].Key == "app.conf" && cm.Items[0].Path == "app.conf" {
				config = true
			}
			if v.Secret != nil && v.Secret.SecretName == app.Spec.SecretRef.Name {
				secret = true
			}
		}
	}
	if !config || !secret {
		t.Fatalf("app read-only mounts: app.conf = %t, referenced Secret = %t", config, secret)
	}
}

func hasWebPort(svc *corev1.Service, port int32) bool {
	for _, p := range svc.Spec.Ports {
		if p.Name == "http" && p.Protocol == corev1.ProtocolTCP && p.Port == port &&
			(p.TargetPort == intstr.FromInt32(port) || p.TargetPort == intstr.FromString("http")) {
			return true
		}
	}
	return false
}
