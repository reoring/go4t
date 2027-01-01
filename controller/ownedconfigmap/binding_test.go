package ownedconfigmap

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"reflect"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const dataKey = "notice.txt"

var request = ctrl.Request{NamespacedName: client.ObjectKey{Namespace: "test", Name: "notice"}}

func primary() *appsv1.Deployment {
	return &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{
		Namespace: request.Namespace, Name: request.Name, UID: "parent",
		Annotations: map[string]string{"text": "first line\n\"second\""},
	}}
}

func ownedChild() *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: request.Namespace, Name: request.Name, UID: "child", ResourceVersion: "11",
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: "apps/v1", Kind: "Deployment", Name: request.Name, UID: "parent", Controller: new(true),
			}},
		},
		Data: map[string]string{dataKey: "old"},
	}
}

func binding(decide func(bool, Child) Action) Binding[*appsv1.Deployment] {
	return Binding[*appsv1.Deployment]{
		New: func() *appsv1.Deployment { return &appsv1.Deployment{} },
		Project: func(p *appsv1.Deployment) (bool, string) {
			return p.Spec.Paused, p.Annotations["text"]
		},
		DataKey: dataKey,
		Decide:  decide,
	}
}

// Keep reads independent of the write destination. Lost replies happen after
// persistence, and the next pass can still see the pre-write snapshot.
type recordingClient struct {
	client.Client
	cache                  client.Reader
	gets, creates, patches int
	failGet                int
	loseReply              bool
	patchBody              []byte
}

func record(objects ...client.Object) *recordingClient {
	api := fake.NewClientBuilder().WithObjects(objects...).Build()
	return &recordingClient{Client: api, cache: api}
}

func (c *recordingClient) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	c.gets++
	if c.gets == c.failGet {
		return io.ErrClosedPipe
	}
	return c.cache.Get(ctx, key, obj, opts...)
}

func (c *recordingClient) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	c.creates++
	if err := c.Client.Create(ctx, obj, opts...); err != nil {
		return err
	}
	if c.loseReply {
		return io.ErrUnexpectedEOF
	}
	return nil
}

func (c *recordingClient) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	c.patches++
	if patch.Type() != types.MergePatchType {
		return errors.New("expected a merge patch")
	}
	body, err := patch.Data(obj)
	if err != nil {
		return err
	}
	c.patchBody = body
	return c.Client.Patch(ctx, obj, patch, opts...)
}

func (c *recordingClient) run(t *testing.T, input bool, want Child, action Action) error {
	t.Helper()
	calls := 0
	b := binding(func(in bool, state Child) Action {
		calls++
		if in != input || state != want {
			t.Fatalf("observed (%t, %d), want (%t, %d)", in, state, input, want)
		}
		return action
	})
	result, err := b.Reconcile(t.Context(), c, request)
	if !result.IsZero() || c.gets != 2 || calls != 1 || c.creates+c.patches > 1 {
		t.Fatalf("result=%+v err=%v gets=%d decisions=%d creates=%d patches=%d", result, err, c.gets, calls, c.creates, c.patches)
	}
	return err
}

func stored(t *testing.T, api client.Client) *corev1.ConfigMap {
	t.Helper()
	cm := &corev1.ConfigMap{}
	if err := api.Get(t.Context(), request.NamespacedName, cm); err != nil {
		t.Fatal(err)
	}
	return cm
}

func TestIncompleteObservationNeverDecides(t *testing.T) {
	deleting := primary()
	deleting.Spec.Paused = true
	deleting.DeletionTimestamp = new(metav1.Now())
	deleting.Finalizers = []string{"example.org/hold"}
	for _, tc := range []struct {
		name              string
		client            *recordingClient
		failGet, wantGets int
	}{
		{"absent primary", record(), 0, 1},
		{"deleting while paused", record(deleting, ownedChild()), 0, 1},
		{"primary read error", record(primary()), 1, 1},
		{"child read error", record(primary()), 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.client
			c.failGet = tc.failGet
			b := binding(func(bool, Child) Action {
				t.Fatal("decided without a complete observation")
				return Noop
			})
			result, err := b.Reconcile(t.Context(), c, request)
			var wantErr error
			if tc.failGet != 0 {
				wantErr = io.ErrClosedPipe
			}
			if !result.IsZero() || !errors.Is(err, wantErr) || c.gets != tc.wantGets || c.creates+c.patches != 0 {
				t.Fatalf("result=%+v err=%v gets=%d creates=%d patches=%d", result, err, c.gets, c.creates, c.patches)
			}
		})
	}
}

func TestProjectionErrorStopsBeforeChildRead(t *testing.T) {
	c := record(primary(), ownedChild())
	b := binding(func(bool, Child) Action {
		t.Fatal("decided after a failed projection")
		return Noop
	})
	invalid := errors.New("invalid projection")
	result, err := b.ReconcileWithProjection(t.Context(), c, request, func(*appsv1.Deployment) (bool, string, error) {
		return true, "untrusted", invalid
	})
	if !errors.Is(err, invalid) || !result.IsZero() || c.gets != 1 || c.creates+c.patches != 0 {
		t.Fatalf("result=%+v err=%v gets=%d creates=%d patches=%d", result, err, c.gets, c.creates, c.patches)
	}
}

func TestCreateLostReplyThenRestart(t *testing.T) {
	p := primary()
	// True need not mean pause. The action, not the raw bit, grants creation.
	p.Spec.Paused = true
	stale := fake.NewClientBuilder().WithObjects(p.DeepCopy()).Build()
	first := record(p)
	first.cache, first.loseReply = stale, true
	if err := first.run(t, true, Missing, Create); !errors.Is(err, io.ErrUnexpectedEOF) || first.creates != 1 {
		t.Fatalf("create: %v, attempts=%d", err, first.creates)
	}
	cm := stored(t, first.Client)
	ref := metav1.GetControllerOf(cm)
	if ref == nil || ref.Name != p.Name || ref.UID != p.UID || ref.APIVersion != "apps/v1" || ref.Kind != "Deployment" ||
		(ref.BlockOwnerDeletion != nil && *ref.BlockOwnerDeletion) || len(cm.OwnerReferences) != 1 || len(cm.Finalizers) != 0 ||
		!maps.Equal(cm.Data, map[string]string{dataKey: p.Annotations["text"]}) {
		t.Fatalf("unexpected creation: %+v", cm)
	}

	lagging := &recordingClient{Client: first.Client, cache: stale}
	if err := lagging.run(t, true, Missing, Create); !apierrors.IsAlreadyExists(err) || lagging.creates != 1 {
		t.Fatalf("stale create: %v, attempts=%d", err, lagging.creates)
	}
	fresh := &recordingClient{Client: first.Client, cache: first.Client}
	if err := fresh.run(t, true, Current, Noop); err != nil || fresh.creates+fresh.patches != 0 {
		t.Fatalf("restart: %v, creates=%d patches=%d", err, fresh.creates, fresh.patches)
	}
	if got := stored(t, first.Client); !reflect.DeepEqual(got, cm) {
		t.Fatalf("recovery changed the persisted child: %+v", got)
	}
}

func TestPatchOnlyOwnedKey(t *testing.T) {
	for _, tc := range []struct {
		name  string
		data  map[string]string
		value string
	}{
		{"absent differs from empty", nil, ""},
		{"replace one", map[string]string{dataKey: "old", "other": "keep"}, "\"quoted\"\nnew"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, cm := primary(), ownedChild()
			p.Annotations["text"] = tc.value
			cm.Data = tc.data
			cm.BinaryData = map[string][]byte{"raw": {0, 1}}
			cm.Labels = map[string]string{"other": "keep"}
			c := record(p, cm)
			before := stored(t, c.Client)
			if err := c.run(t, false, Drifted, PatchKey); err != nil || c.patches != 1 {
				t.Fatalf("patch: %v, attempts=%d", err, c.patches)
			}
			// The fake client checks version conflicts but not UID immutability.
			var patch map[string]map[string]string
			if err := json.Unmarshal(c.patchBody, &patch); err != nil {
				t.Fatal(err)
			}
			meta := patch["metadata"]
			if meta["uid"] != string(before.UID) || meta["resourceVersion"] != before.ResourceVersion ||
				!maps.Equal(patch["data"], map[string]string{dataKey: tc.value}) {
				t.Fatalf("unbounded or unguarded patch: %s", c.patchBody)
			}
			after := stored(t, c.Client)
			before.ResourceVersion = after.ResourceVersion
			if before.Data == nil {
				before.Data = make(map[string]string)
			}
			before.Data[dataKey] = tc.value
			if !reflect.DeepEqual(after, before) {
				t.Fatalf("child after patch: %+v, want %+v", after, before)
			}
		})
	}
}

func TestLaggingPatchCannotOverwriteReplacement(t *testing.T) {
	replacement := ownedChild()
	replacement.UID, replacement.ResourceVersion = "replacement", "13"
	replacement.OwnerReferences = nil
	replacement.Data[dataKey] = "foreign"
	stale := record(primary(), replacement)
	stale.cache = fake.NewClientBuilder().WithObjects(primary(), ownedChild()).Build()
	before := stored(t, stale.Client)
	if err := stale.run(t, false, Drifted, PatchKey); !apierrors.IsConflict(err) || stale.patches != 1 {
		t.Fatalf("stale patch: %v, attempts=%d", err, stale.patches)
	}
	fresh := &recordingClient{Client: stale.Client, cache: stale.Client}
	if err := fresh.run(t, false, Foreign, Blocked); err != nil || fresh.creates+fresh.patches != 0 {
		t.Fatalf("re-observation: %v, creates=%d patches=%d", err, fresh.creates, fresh.patches)
	}
	if got := stored(t, stale.Client); !reflect.DeepEqual(got, before) {
		t.Fatalf("changed replacement: %+v", got)
	}
}

func TestNoWriteBoundaries(t *testing.T) {
	terminating := func(cm *corev1.ConfigMap) {
		cm.DeletionTimestamp = new(metav1.Now())
		cm.Finalizers = []string{"example.org/hold"}
	}
	for _, tc := range []struct {
		name    string
		change  func(*corev1.ConfigMap)
		state   Child
		action  Action
		wantErr string
	}{
		{"paused drift", nil, Drifted, Noop, ""},
		{"terminating", terminating, Terminating, Wait, ""},
		{"foreign before terminating", func(cm *corev1.ConfigMap) { terminating(cm); cm.OwnerReferences = nil }, Foreign, Blocked, ""},
		{"owner UID", func(cm *corev1.ConfigMap) { cm.OwnerReferences[0].UID = "old" }, Foreign, Blocked, ""},
		{"owner name", func(cm *corev1.ConfigMap) { cm.OwnerReferences[0].Name = "other" }, Foreign, Blocked, ""},
		{"owner kind", func(cm *corev1.ConfigMap) { cm.OwnerReferences[0].Kind = "Other" }, Foreign, Blocked, ""},
		{"owner API", func(cm *corev1.ConfigMap) { cm.OwnerReferences[0].APIVersion = "other/v1" }, Foreign, Blocked, ""},
		{"not controller", func(cm *corev1.ConfigMap) { cm.OwnerReferences[0].Controller = nil }, Foreign, Blocked, ""},
		{"paused immutable", func(cm *corev1.ConfigMap) { cm.Immutable = new(true) }, Drifted, Noop, ""},
		{"immutable drift", func(cm *corev1.ConfigMap) { cm.Immutable = new(true) }, Drifted, PatchKey, "immutable"},
		{"binary collision", func(cm *corev1.ConfigMap) { cm.Data = nil; cm.BinaryData = map[string][]byte{dataKey: {1}} }, Drifted, PatchKey, "binaryData"},
		{"missing child UID", func(cm *corev1.ConfigMap) { cm.UID = "" }, Drifted, PatchKey, "UID"},
		{"no adoption", func(cm *corev1.ConfigMap) { cm.OwnerReferences = nil }, Foreign, PatchKey, "not an owned"},
		{"no recreate", nil, Drifted, Create, "cannot create"},
		{"unknown action", nil, Drifted, Action(99), "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, cm := primary(), ownedChild()
			p.Spec.Paused = tc.action == Noop
			if tc.change != nil {
				tc.change(cm)
			}
			c := record(p, cm)
			err := c.run(t, p.Spec.Paused, tc.state, tc.action)
			if (err == nil) != (tc.wantErr == "") || (err != nil && !strings.Contains(err.Error(), tc.wantErr)) || c.creates+c.patches != 0 {
				t.Fatalf("err=%v, want %q and no writes; creates=%d patches=%d", err, tc.wantErr, c.creates, c.patches)
			}
		})
	}
}
