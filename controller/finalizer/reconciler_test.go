package finalizer_test

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/reoring/go4t/controller/finalizer"
	"github.com/reoring/go4t/controller/finalizer/policy"
	"github.com/reoring/go4t/controller/workflow"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

const sibling = "example.org/retain"

var req = ctrl.Request{NamespacedName: client.ObjectKey{Namespace: "default", Name: "registration"}}

// The second fixture is a registration request, not the GC-only WebApplication.
// Its ConfigMap pins a database StatefulSet. Only live registration needs a
// valid reference and a ready database; the external target never follows it.
func controller(c client.Client, provider workflow.Provider) *finalizer.Reconciler[*corev1.ConfigMap] {
	return &finalizer.Reconciler[*corev1.ConfigMap]{
		Client: c, Provider: provider,
		NewPrimary: func() *corev1.ConfigMap { return &corev1.ConfigMap{} },
		Live:       databaseGate,
	}
}

func databaseGate(ctx context.Context, c client.Reader, p *corev1.ConfigMap) (policy.Gate, error) {
	name, uid := p.Data["database"], p.Data["databaseUID"]
	if name == "" || uid == "" {
		return policy.GateInvalid, nil
	}
	db := &appsv1.StatefulSet{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: p.Namespace, Name: name}, db); err != nil {
		if apierrors.IsNotFound(err) {
			return policy.GatePending, nil
		}
		return policy.GateUnread, err
	}
	if string(db.UID) != uid || !db.DeletionTimestamp.IsZero() || db.Status.ObservedGeneration != db.Generation || db.Status.ReadyReplicas == 0 {
		return policy.GatePending, nil
	}
	return policy.GateEligible, nil
}

func request() *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Namespace: req.Namespace, Name: req.Name, UID: "request-a", Annotations: map[string]string{"other": "untouched"}},
		Data:       map[string]string{"database": "db", "databaseUID": "db-a"},
	}
}

func database() *appsv1.StatefulSet {
	return &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: req.Namespace, Name: "db", UID: "db-a", Generation: 2},
		Status:     appsv1.StatefulSetStatus{ObservedGeneration: 2, Replicas: 1, ReadyReplicas: 1},
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func stored(t *testing.T, c client.Reader, want ...string) *corev1.ConfigMap {
	t.Helper()
	p := &corev1.ConfigMap{}
	must(t, c.Get(t.Context(), req.NamespacedName, p))
	if !slices.Equal(p.Finalizers, want) || p.Annotations["other"] != "untouched" {
		t.Fatalf("metadata = %+v; want finalizers %v and preserved annotation", p.ObjectMeta, want)
	}
	return p
}

func open(t *testing.T, dir string) *workflow.Store {
	t.Helper()
	s, err := workflow.Open(dir, time.Now)
	must(t, err)
	return s
}

func authorize(t *testing.T, s *workflow.Store, p *corev1.ConfigMap) workflow.Grant {
	t.Helper()
	g := workflow.Grant{Key: finalizer.Key(p.UID), Epoch: 1, Deadline: time.Now().UTC().Add(time.Hour)}
	must(t, s.Authorize(t.Context(), g))
	return g
}

func checkClosed(t *testing.T, s *workflow.Store, k workflow.Key) {
	t.Helper()
	state, err := s.Observe(t.Context(), k)
	must(t, err)
	_, found, err := s.Lookup(t.Context(), k)
	must(t, err)
	if state != workflow.Closed || found {
		t.Fatalf("receipt = %v, registration present = %t", state, found)
	}
}

// Inject loss on the wire, not in the receiver. A queued Apply has left the
// controller but has not reached the Store when its caller loses the reply.
type wire struct {
	workflow.Provider
	calls     []string
	loseReply bool
	queue     *workflow.Grant
	readErr   error
}

func (w *wire) Observe(ctx context.Context, k workflow.Key) (workflow.State, error) {
	w.calls = append(w.calls, "observe")
	state, err := w.Provider.Observe(ctx, k)
	if err != nil {
		return state, err
	}
	return state, w.readErr
}

func (w *wire) Current(ctx context.Context, k workflow.Key) (workflow.Grant, error) {
	w.calls = append(w.calls, "current")
	return w.Provider.Current(ctx, k)
}

func (w *wire) reply(err error) error {
	if err == nil && w.loseReply {
		return io.ErrUnexpectedEOF
	}
	return err
}

func (w *wire) Apply(ctx context.Context, g workflow.Grant) error {
	w.calls = append(w.calls, "apply")
	if w.queue != nil {
		*w.queue = g
		return io.ErrUnexpectedEOF
	}
	return w.reply(w.Provider.Apply(ctx, g))
}

func (w *wire) Close(ctx context.Context, k workflow.Key) error {
	w.calls = append(w.calls, "close")
	return w.reply(w.Provider.Close(ctx, k))
}

type patchRecorder struct {
	client.Client
	wire *wire
}

func (c patchRecorder) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	c.wire.calls = append(c.wire.calls, "patch")
	return c.Client.Patch(ctx, obj, patch, opts...)
}

func (w *wire) pass(t *testing.T, c client.Client, timer bool, wantErr error, calls ...string) {
	t.Helper()
	w.calls = nil
	r := controller(patchRecorder{c, w}, w)
	r.Live = func(ctx context.Context, reader client.Reader, p *corev1.ConfigMap) (policy.Gate, error) {
		w.calls = append(w.calls, "live")
		return databaseGate(ctx, reader, p)
	}
	result, err := r.Reconcile(t.Context(), req)
	if !errors.Is(err, wantErr) || !slices.Equal(w.calls, calls) || timer && result.RequeueAfter <= 0 || !timer && !result.IsZero() {
		t.Fatalf("got %v, %+v, %v; want %v, timer=%t, %v", w.calls, result, err, calls, timer, wantErr)
	}
}

func TestLostRepliesRestartAndRelease(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	p, db := request(), database()
	p.Finalizers = []string{sibling}
	loseProtection := true
	c := fake.NewClientBuilder().WithObjects(p, db).WithInterceptorFuncs(interceptor.Funcs{
		Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			if err := c.Patch(ctx, obj, patch, opts...); err != nil {
				return err
			}
			if loseProtection {
				loseProtection = false
				return io.ErrUnexpectedEOF
			}
			return nil
		},
	}).Build()
	s := open(t, dir)
	g := authorize(t, s, p)
	w := &wire{Provider: s, loseReply: true}
	w.pass(t, c, false, io.ErrUnexpectedEOF, "live", "patch")
	protected := stored(t, c, sibling, finalizer.Name)
	w.pass(t, c, false, io.ErrUnexpectedEOF, "live", "observe", "current", "apply")

	// A fresh process sees the durable binding, not the missing acknowledgement.
	s = open(t, dir)
	registration, found, err := s.Lookup(ctx, g.Key)
	if err != nil || !found || registration.Grant != g {
		t.Fatalf("registration = %+v, found = %t, err = %v", registration, found, err)
	}
	w = &wire{Provider: s}
	w.pass(t, c, false, nil, "live", "observe")
	if stored(t, c, sibling, finalizer.Name).ResourceVersion != protected.ResourceVersion {
		t.Fatal("stable registration changed the primary")
	}

	must(t, s.Revoke(ctx, g.Key))
	must(t, c.Delete(ctx, db))
	protected.Data = nil // Even live validation would fail now.
	must(t, c.Update(ctx, protected))
	must(t, c.Delete(ctx, protected))
	w.loseReply = true
	w.pass(t, c, false, io.ErrUnexpectedEOF, "observe", "close")
	stored(t, c, sibling, finalizer.Name)
	s = open(t, dir)
	checkClosed(t, s, g.Key)
	// A Closed payload accompanying an error is not evidence.
	w = &wire{Provider: s, readErr: io.ErrClosedPipe}
	w.pass(t, c, false, io.ErrClosedPipe, "observe")
	stored(t, c, sibling, finalizer.Name)
	w.readErr = nil
	w.pass(t, c, false, nil, "observe", "patch")
	stored(t, c, sibling)
	w.pass(t, c, false, nil)
}

func TestCloseWithoutGrantAndLateApply(t *testing.T) {
	for _, tc := range []struct {
		name    string
		delayed bool
	}{{"absent", false}, {"in flight", true}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, dir := t.Context(), t.TempDir()
			p, db := request(), database()
			c := fake.NewClientBuilder().WithObjects(p, db).Build()
			s := open(t, dir)
			w := &wire{Provider: s}
			w.pass(t, c, false, nil, "live", "patch")
			var inFlight workflow.Grant
			if tc.delayed {
				g := authorize(t, s, p)
				w.queue = &inFlight
				w.pass(t, c, false, io.ErrUnexpectedEOF, "live", "observe", "current", "apply")
				if inFlight != g {
					t.Fatalf("sent %+v, want %+v", inFlight, g)
				}
			}
			must(t, c.Delete(ctx, db))
			must(t, c.Delete(ctx, stored(t, c, finalizer.Name)))
			w = &wire{Provider: open(t, dir)}
			w.pass(t, c, true, nil, "observe", "close")
			stored(t, c, finalizer.Name) // success was not a completion read
			w.pass(t, c, false, nil, "observe", "patch")
			if err := c.Get(ctx, req.NamespacedName, &corev1.ConfigMap{}); !apierrors.IsNotFound(err) {
				t.Fatalf("last finalizer not released: %v", err)
			}
			w.pass(t, c, false, nil)
			if tc.delayed && !errors.Is(s.Apply(ctx, inFlight), workflow.ErrClosed) {
				t.Fatal("delayed Apply escaped the fence")
			}
			checkClosed(t, open(t, dir), finalizer.Key(p.UID))
		})
	}
}

func TestMissingInputsAndRenewal(t *testing.T) {
	ctx := t.Context()
	p := request()
	c := fake.NewClientBuilder().WithObjects(p).Build()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s, err := workflow.Open(t.TempDir(), func() time.Time { return now })
	must(t, err)
	w := &wire{Provider: s}
	w.pass(t, c, true, nil, "live") // no database; no obligation yet
	stored(t, c)
	must(t, c.Create(ctx, database()))
	w.pass(t, c, false, nil, "live", "patch")
	w.pass(t, c, true, nil, "live", "observe") // no grant
	g := workflow.Grant{Key: finalizer.Key(p.UID), Epoch: 1, Deadline: now.Add(time.Minute)}
	must(t, s.Authorize(ctx, g))
	now = g.Deadline
	w.pass(t, c, true, nil, "live", "observe", "current")
	must(t, s.Revoke(ctx, g.Key))
	w.pass(t, c, true, nil, "live", "observe")
	g.Epoch++
	g.Deadline = now.Add(time.Minute)
	must(t, s.Authorize(ctx, g))
	w.pass(t, c, true, nil, "live", "observe", "current", "apply")
	w.pass(t, c, false, nil, "live", "observe")
	got, found, err := s.Lookup(ctx, g.Key)
	if err != nil || !found || got.Grant != g {
		t.Fatalf("renewed grant not applied: %+v, found=%t, err=%v", got, found, err)
	}
}

func TestReadFailureNeverCreatesAnObligation(t *testing.T) {
	for _, failPrimary := range []bool{true, false} {
		c := fake.NewClientBuilder().WithObjects(request(), database()).WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if _, primary := obj.(*corev1.ConfigMap); primary == failPrimary {
					return io.ErrClosedPipe
				}
				return c.Get(ctx, key, obj, opts...)
			},
		}).Build()
		w := &wire{Provider: open(t, t.TempDir())}
		if failPrimary {
			w.pass(t, c, false, io.ErrClosedPipe)
		} else {
			w.pass(t, c, false, io.ErrClosedPipe, "live")
		}
	}
}
