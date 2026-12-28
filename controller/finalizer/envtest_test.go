package finalizer_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/reoring/go4t/controller/finalizer"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metrics "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

func TestFinalizerEnvtest(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("set KUBEBUILDER_ASSETS to the envtest binary directory")
	}
	env := &envtest.Environment{UseExistingCluster: new(false)}
	cfg, err := env.Start()
	if env.Config != nil {
		t.Cleanup(func() { must(t, env.Stop()) })
	}
	must(t, err)
	c, err := client.New(cfg, client.Options{})
	must(t, err)

	t.Run("Manager", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		labels := map[string]string{"app": "db"}
		db := &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: "db", Namespace: req.Namespace},
			Spec: appsv1.StatefulSetSpec{
				ServiceName: "db",
				Selector:    &metav1.LabelSelector{MatchLabels: labels},
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{Labels: labels},
					Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "db", Image: "postgres:17"}}},
				},
			},
		}
		must(t, c.Create(ctx, db))
		// envtest has no StatefulSet controller. Publish the input it owns.
		db.Status = appsv1.StatefulSetStatus{ObservedGeneration: db.Generation, Replicas: 1, ReadyReplicas: 1}
		must(t, c.Status().Update(ctx, db))
		p := request()
		p.UID = ""
		p.Data["databaseUID"] = string(db.UID)
		must(t, c.Create(ctx, p))
		s := open(t, t.TempDir())
		g := authorize(t, s, p)
		mgr, err := ctrl.NewManager(cfg, ctrl.Options{
			Cache:   cache.Options{DefaultNamespaces: map[string]cache.Config{req.Namespace: {}}},
			Metrics: metrics.Options{BindAddress: "0"},
		})
		must(t, err)
		must(t, controller(mgr.GetClient(), s).SetupWithManager(mgr))
		done := make(chan error, 1)
		go func() { done <- mgr.Start(ctx) }()
		t.Cleanup(func() {
			select {
			case err := <-done:
				must(t, err)
			case <-time.After(10 * time.Second):
				t.Error("manager did not stop")
			}
		})

		// Only the metadata update from protection can wake the next pass.
		must(t, wait.PollUntilContextTimeout(ctx, 25*time.Millisecond, 10*time.Second, true, func(ctx context.Context) (bool, error) {
			got, found, err := s.Lookup(ctx, g.Key)
			return found && got.Grant == g, err
		}))
		protected := stored(t, c, finalizer.Name)
		must(t, c.Delete(ctx, db))
		must(t, c.Delete(ctx, protected))
		// No dependency or primary edit is needed after Close to get a receipt.
		must(t, wait.PollUntilContextTimeout(ctx, 25*time.Millisecond, 10*time.Second, true, func(ctx context.Context) (bool, error) {
			err := c.Get(ctx, req.NamespacedName, &corev1.ConfigMap{})
			return apierrors.IsNotFound(err), client.IgnoreNotFound(err)
		}))
		checkClosed(t, s, g.Key)
	})

	t.Run("ReleaseCAS", func(t *testing.T) {
		p := request()
		p.UID = ""
		p.Finalizers = []string{finalizer.Name, sibling}
		must(t, c.Create(t.Context(), p))
		must(t, c.Delete(t.Context(), p))
		testReleaseCAS(t, c)
	})
}
