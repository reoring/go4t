package consumer_test

import (
	"net/http"
	"os"
	"testing"
	"time"

	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metrics "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

// Count even writes elided by the server. Only the synchronous test client
// uses this transport; each manager has its own client.
type traffic struct {
	http.RoundTripper
	writes []string
}

func (c *traffic) RoundTrip(req *http.Request) (*http.Response, error) {
	switch req.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		c.writes = append(c.writes, req.Method)
	}
	return c.RoundTripper.RoundTrip(req)
}

func TestEnvtest(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("set KUBEBUILDER_ASSETS to the envtest binary directory")
	}
	env := &envtest.Environment{
		UseExistingCluster:    new(false), // Never honor USE_EXISTING_CLUSTER.
		CRDDirectoryPaths:     []string{"publication/crd.yaml", "configmap/crd.yaml"},
		ErrorIfCRDPathMissing: true,
	}
	cfg, err := env.Start()
	if env.Config != nil {
		t.Cleanup(func() { must(t, env.Stop()) })
	}
	must(t, err)
	transport, err := rest.TransportFor(cfg)
	must(t, err)
	requests := &traffic{RoundTripper: transport}
	c, err := client.NewWithWatch(cfg, client.Options{HTTPClient: &http.Client{Transport: requests, Timeout: 10 * time.Second}})
	must(t, err)
	t.Run("Publication", func(t *testing.T) { testPublication(t, cfg, c, requests) })
	t.Run("ConfigAdmission", func(t *testing.T) { testConfigAdmission(t, c) })
	t.Run("ConfigReconcile", func(t *testing.T) { testConfigReconcile(t, c, requests) })
	t.Run("ConfigColdManager", func(t *testing.T) { testConfigManager(t, cfg, c) })
	// Replace the schema only after both managers have stopped.
	t.Run("PublicationUpgrade", func(t *testing.T) { testPublicationUpgrade(t, c, requests) })
}

func startManager(t *testing.T, cfg *rest.Config, setup func(ctrl.Manager) error) {
	t.Helper()
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{Metrics: metrics.Options{BindAddress: "0"}})
	must(t, err)
	must(t, setup(mgr))
	ctx := t.Context() // Canceled before this subtest's cleanups run.
	done := make(chan error, 1)
	go func() { done <- mgr.Start(ctx) }()
	t.Cleanup(func() {
		select {
		case err := <-done:
			must(t, err)
		case <-time.After(10 * time.Second):
			t.Error("manager failed to stop")
		}
	})
}
