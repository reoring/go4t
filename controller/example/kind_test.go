package example_test

import (
	"context"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	ext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

// Use only the isolated file written by kind create cluster --kubeconfig.
// Never discover a context from KUBECONFIG, ~/.kube/config or in-cluster auth.
func kindConfig(t *testing.T) *rest.Config {
	t.Helper()
	path := os.Getenv("GO4T_KIND_KUBECONFIG")
	if path == "" {
		t.Skip("set GO4T_KIND_KUBECONFIG to a fresh disposable Kind cluster's dedicated kubeconfig")
	}
	raw, err := clientcmd.LoadFromFile(path)
	must(t, err)
	name := raw.CurrentContext
	current := raw.Contexts[name]
	cluster := raw.Clusters[name]
	if len(raw.Contexts) != 1 || len(raw.Clusters) != 1 || len(raw.AuthInfos) != 1 || !strings.HasPrefix(name, "kind-") || current == nil || current.Cluster != name || cluster == nil {
		t.Fatal("GO4T_KIND_KUBECONFIG must contain a single dedicated kind-* context and cluster")
	}
	server, err := url.Parse(cluster.Server)
	must(t, err)
	if server.Scheme != "https" || !net.ParseIP(server.Hostname()).IsLoopback() || cluster.ProxyURL != "" {
		t.Fatal("refusing a non-local or proxied Kind API endpoint")
	}
	cfg, err := clientcmd.NewNonInteractiveClientConfig(*raw, name, nil, nil).ClientConfig()
	must(t, err)
	return cfg
}

func kindFixtures(t *testing.T, cfg *rest.Config, prefix string, crds ...*ext.CustomResourceDefinition) (client.Client, *corev1.Namespace) {
	t.Helper()
	s := scheme(t)
	must(t, ext.AddToScheme(s))
	c, err := client.New(cfg, client.Options{Scheme: s})
	must(t, err)
	for _, crd := range crds {
		createFixture(t, c, crd)
	}
	must(t, envtest.WaitForCRDs(cfg, crds, envtest.CRDInstallOptions{
		PollInterval: 100 * time.Millisecond, MaxTime: 15 * time.Second,
	}))
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: prefix}}
	createFixture(t, c, ns)
	return c, ns
}

func TestKindGarbageCollection(t *testing.T) {
	cfg := kindConfig(t)
	c, ns := kindFixtures(t, cfg, "go4t-gc-", primaryCRD("Message", "suspended", "message"))
	ctx := t.Context()
	control := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: ns.Name, Name: "unrelated"}}
	must(t, c.Create(ctx, control))
	m := newMessage(ns.Name, "greeting")
	must(t, c.Create(ctx, m))
	must(t, reconcileMessage(t, c, m))
	cm := childOf(t, c, m, "Message", "message", m.Spec.Message)
	m.Spec.Suspended = true
	must(t, c.Update(ctx, m))
	must(t, reconcileMessage(t, c, m))
	if paused := childOf(t, c, m, "Message", "message", m.Spec.Message); paused.UID != cm.UID || paused.ResourceVersion != cm.ResourceVersion {
		t.Fatal("suspending the primary changed its child")
	}

	// There is no running reconciler. Only the cluster's garbage collector
	// can remove the dependent after this background deletion.
	must(t, c.Delete(ctx, m, client.Preconditions{UID: &m.UID}, client.PropagationPolicy(metav1.DeletePropagationBackground)))
	waitDeleted(t, ctx, c, m)
	waitDeleted(t, ctx, c, cm)
	got := &corev1.ConfigMap{}
	must(t, c.Get(ctx, client.ObjectKeyFromObject(control), got))
	if got.UID != control.UID || got.ResourceVersion != control.ResourceVersion {
		t.Fatal("unrelated ConfigMap changed during garbage collection")
	}
}

// Create, never install-or-update: an existing fixture is not ours to remove.
// Cleanup is LIFO so that the namespace is gone before its CRD is removed.
func createFixture(t *testing.T, c client.Client, obj client.Object) {
	t.Helper()
	must(t, c.Create(t.Context(), obj))
	uid := obj.GetUID()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		must(t, client.IgnoreNotFound(c.Delete(ctx, obj, client.Preconditions{UID: &uid})))
		waitDeleted(t, ctx, c, obj)
	})
}

func waitDeleted(t *testing.T, ctx context.Context, c client.Reader, obj client.Object) {
	t.Helper()
	key := client.ObjectKeyFromObject(obj)
	current := obj.DeepCopyObject().(client.Object)
	err := wait.PollUntilContextTimeout(ctx, 200*time.Millisecond, 40*time.Second, true, func(ctx context.Context) (bool, error) {
		err := c.Get(ctx, key, current)
		return apierrors.IsNotFound(err), client.IgnoreNotFound(err)
	})
	if err != nil {
		t.Fatalf("waiting for %T %s to disappear: %v", obj, key, err)
	}
}
