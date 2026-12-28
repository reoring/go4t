package webapp

import (
	"context"
	"errors"
	"io"
	"reflect"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func projectionTarget() Target {
	return Target{
		Key:   client.ObjectKey{Namespace: "apps", Name: "site"},
		Owner: metav1.OwnerReference{APIVersion: "example.org/v1", Kind: "WebApplication", Name: "site", UID: "parent", Controller: new(true)},
		Spec:  Spec{Config: "abc", Secret: Reference{Name: "credentials", UID: "never-project-this"}, Image: "cache:1", Port: 11211, Replicas: 1},
	}
}

type childClient struct {
	client.Client
	gets, creates, patches int
	failGet                int
	patchErr               error
}

func childAPI(objects ...client.Object) *childClient {
	return &childClient{Client: fake.NewClientBuilder().WithObjects(objects...).Build()}
}

func (c *childClient) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	c.gets++
	if c.gets == c.failGet {
		return io.ErrClosedPipe
	}
	return c.Client.Get(ctx, key, obj, opts...)
}

func (c *childClient) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	c.creates++
	// The fake server does not assign UIDs or deployment generations.
	obj.SetUID(types.UID(reflect.TypeOf(obj).Elem().Name()))
	obj.SetGeneration(1)
	return c.Client.Create(ctx, obj, opts...)
}

func (c *childClient) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	c.patches++
	if c.patchErr != nil {
		return c.patchErr
	}
	return c.Client.Patch(ctx, obj, patch, opts...)
}

func (c *childClient) observe(t *testing.T, target Target) (*Children, Facts) {
	t.Helper()
	before := c.gets
	children, err := ObserveChildren(t.Context(), c, target)
	if err != nil || c.gets != before+3 {
		t.Fatalf("child observation: %v, reads=%d", err, c.gets-before)
	}
	f := Facts{Database: Ready, Secret: Ready, Valid: true}
	children.Classify(&f)
	if !f.Valid || f.Database != Ready || f.Secret != Ready {
		t.Fatal("child classification erased earlier observations")
	}
	return children, f
}

func (c *childClient) load(t *testing.T, objects ...client.Object) {
	t.Helper()
	for _, obj := range objects {
		if err := c.Client.Get(t.Context(), projectionTarget().Key, obj); err != nil {
			t.Fatal(err)
		}
	}
}

func TestChildrenCreateAndConverge(t *testing.T) {
	target, c := projectionTarget(), childAPI()
	for i, tc := range []struct {
		want   [3]Child
		action Action
	}{
		{[3]Child{Absent, Absent, Absent}, SyncConfigMap},
		{[3]Child{Current, Absent, Absent}, SyncDeployment},
		{[3]Child{Current, Current, Absent}, SyncService},
	} {
		ch, f := c.observe(t, target)
		if got := [3]Child{f.ConfigMap, f.Deployment, f.Service}; got != tc.want || f.Available {
			t.Fatalf("before %d: %+v", tc.action, f)
		}
		if i == 0 && ch.Apply(t.Context(), c, SyncDeployment) == nil {
			t.Fatal("deployment bypassed the missing ConfigMap")
		}
		if err := ch.Apply(t.Context(), c, tc.action); err != nil || c.creates != i+1 || c.patches != 0 || c.gets != 3*(i+1) {
			t.Fatalf("action %d: err=%v, get/create/patch=%d/%d/%d", tc.action, err, c.gets, c.creates, c.patches)
		}
	}
	cm, d, svc := &corev1.ConfigMap{}, &appsv1.Deployment{}, &corev1.Service{}
	c.load(t, cm, d, svc)
	for _, obj := range []client.Object{cm, d, svc} {
		if !reflect.DeepEqual(metav1.GetControllerOf(obj), &target.Owner) || len(obj.GetOwnerReferences()) != 1 {
			t.Fatalf("%T: wrong controller: %+v", obj, obj.GetOwnerReferences())
		}
	}
	if len(cm.Data) != 1 || cm.Data["app.conf"] != target.Spec.Config ||
		d.Spec.Template.Annotations["go4t.dev/config-digest"] != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatal("wrong ConfigMap key or digest for abc")
	}
	pod := d.Spec.Template.Spec
	if len(pod.Containers) != 1 || len(pod.Volumes) != 2 || len(pod.Containers[0].VolumeMounts) != 2 {
		t.Fatalf("missing app or input mounts: %+v", pod)
	}
	app := pod.Containers[0]
	if app.Name != "app" || app.Image != target.Spec.Image || len(app.Command) != 0 || len(app.Args) != 0 ||
		len(app.Ports) != 1 || app.Ports[0].Name != "http" || app.Ports[0].Protocol != corev1.ProtocolTCP || app.Ports[0].ContainerPort != target.Spec.Port {
		t.Fatalf("incorrect application container: %+v", app)
	}
	mounts := map[string]string{}
	for _, m := range app.VolumeMounts {
		if !m.ReadOnly || m.MountPath == "" {
			t.Fatalf("unsafe input mount: %+v", m)
		}
		mounts[m.Name] = m.MountPath
	}
	config, secret := pod.Volumes[0], pod.Volumes[1]
	if config.ConfigMap == nil || config.ConfigMap.Name != cm.Name || len(config.ConfigMap.Items) != 1 ||
		config.ConfigMap.Items[0].Key != "app.conf" || config.ConfigMap.Items[0].Path != "app.conf" ||
		secret.Secret == nil || secret.Secret.SecretName != target.Spec.Secret.Name ||
		mounts[config.Name] == "" || mounts[secret.Name] == "" || mounts[config.Name] == mounts[secret.Name] {
		t.Fatalf("unbound config or secret: %+v", pod.Volumes)
	}
	if d.Spec.Selector.MatchLabels["go4t.dev/owner"] != "parent" || d.Spec.Template.Labels["go4t.dev/owner"] != "parent" ||
		svc.Spec.Selector["go4t.dev/owner"] != "parent" || svc.Spec.Type != corev1.ServiceTypeClusterIP ||
		len(svc.Spec.Ports) != 1 || svc.Spec.Ports[0].Name != "http" || svc.Spec.Ports[0].Protocol != corev1.ProtocolTCP ||
		svc.Spec.Ports[0].Port != target.Spec.Port || svc.Spec.Ports[0].TargetPort.IntVal != target.Spec.Port {
		t.Fatal("selector or router does not match the application")
	}
	target.Spec.Secret.UID = "explicit-rebinding"
	ch, f := c.observe(t, target)
	if f.ConfigMap != Current || f.Deployment != Current || f.Service != Current || f.Available {
		t.Fatalf("expected unchanged projections before rollout, got %+v", f)
	}
	for _, action := range []Action{Noop, SyncDeployment, SyncConfigMap, SyncService} {
		if err := ch.Apply(t.Context(), c, action); err != nil || c.creates != 3 || c.patches != 0 {
			t.Fatalf("non-quiet fixed point: action=%d err=%v creates=%d patches=%d", action, err, c.creates, c.patches)
		}
	}
}

func TestChildrenIncompleteReadsAndCreateRace(t *testing.T) {
	for read := 1; read <= 3; read++ {
		c := childAPI()
		c.failGet = read
		ch, err := ObserveChildren(t.Context(), c, projectionTarget())
		if ch != nil || !errors.Is(err, io.ErrClosedPipe) || c.gets != read {
			t.Fatalf("read %d: snapshot=%v err=%v gets=%d", read, ch, err, c.gets)
		}
	}
	c := childAPI()
	ch, _ := c.observe(t, projectionTarget())
	occupied := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "site", Namespace: "apps", UID: "foreign"}}
	if err := c.Client.Create(t.Context(), occupied); err != nil {
		t.Fatal(err)
	}
	if err := ch.Apply(t.Context(), c, SyncConfigMap); !apierrors.IsAlreadyExists(err) || c.creates != 1 || c.patches != 0 {
		t.Fatalf("create race: %v, creates=%d patches=%d", err, c.creates, c.patches)
	}
}

func TestConfigMapEmptyKeyAndWritePreconditions(t *testing.T) {
	target := projectionTarget()
	target.Spec.Config = ""
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Namespace: target.Key.Namespace, Name: target.Key.Name, UID: "config", ResourceVersion: "12",
		OwnerReferences: []metav1.OwnerReference{target.Owner},
	}}
	for _, omitUID := range []bool{false, true} {
		incomplete := cm.DeepCopy()
		if omitUID {
			incomplete.UID = ""
		} else {
			incomplete.ResourceVersion = ""
		}
		p, _ := projectConfigMap(target, incomplete)
		c := childAPI(cm)
		if err := p.apply(t.Context(), c); err == nil || c.patches != 0 {
			t.Fatalf("unguarded repair: err=%v attempts=%d", err, c.patches)
		}
	}
	c := childAPI(cm)
	ch, f := c.observe(t, target)
	if f.ConfigMap != Drifted {
		t.Fatalf("absent key looked empty: %+v", f)
	}
	if err := ch.Apply(t.Context(), c, SyncConfigMap); err != nil {
		t.Fatal(err)
	}
	got := &corev1.ConfigMap{}
	c.load(t, got)
	if value, ok := got.Data["app.conf"]; !ok || value != "" {
		t.Fatalf("missing empty key after repair: %q", got.Data)
	}
}

func TestChildMutationBoundToInstanceAndVersion(t *testing.T) {
	cm, d, svc := projectionFixture(t)
	cm.Data["app.conf"] = "old"
	d.Spec.Template.Spec.Containers[0].Image = "old"
	svc.Spec.Ports[0].Port++
	for _, tc := range []struct {
		obj    client.Object
		action Action
	}{
		{cm, SyncConfigMap}, {d, SyncDeployment}, {svc, SyncService},
	} {
		for _, replacement := range []bool{false, true} {
			stale := childAPI(tc.obj)
			if tc.action == SyncDeployment {
				current := cm.DeepCopy()
				current.Data["app.conf"] = "abc"
				stale = childAPI(current, tc.obj)
			}
			ch, _ := stale.observe(t, projectionTarget())
			live := tc.obj.DeepCopyObject().(client.Object)
			if replacement {
				live.SetUID("replacement") // hold RV constant to test UID independently
				live.SetOwnerReferences(nil)
			} else {
				live.SetResourceVersion("9999")
			}
			api := childAPI(live)
			if err := ch.Apply(t.Context(), api, tc.action); err == nil || api.patches != 1 || api.gets != 0 || api.creates != 0 {
				t.Fatalf("%T stale mutation (replacement=%v): err=%v get/create/patch=%d/%d/%d", tc.obj, replacement, err, api.gets, api.creates, api.patches)
			}
			after := live.DeepCopyObject().(client.Object)
			api.load(t, after)
			if !reflect.DeepEqual(after, live) {
				t.Fatalf("stale mutation changed %T", tc.obj)
			}
		}
	}
	c := childAPI(cm)
	ch, _ := c.observe(t, projectionTarget())
	c.patchErr = apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, cm.Name, io.ErrUnexpectedEOF)
	if err := ch.Apply(t.Context(), c, SyncConfigMap); !apierrors.IsConflict(err) || c.patches != 1 {
		t.Fatalf("conflict: err=%v patches=%d", err, c.patches)
	}
	if err := ch.Apply(t.Context(), c, SyncConfigMap); err == nil || c.patches != 1 {
		t.Fatalf("retried stale patch: err=%v patches=%d", err, c.patches)
	}
}
