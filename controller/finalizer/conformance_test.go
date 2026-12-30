//go:build conformancepoc

package finalizer_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/cmd/go4t/testdata/conformance"
	"github.com/reoring/go4t/controller/finalizer"
	"github.com/reoring/go4t/controller/workflow"
	"github.com/reoring/go4t/replay"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// Commands are not replay.Run's one-to-one events. Fix the grouping before
// either execution. Observe/Submit is one Reconcile, not two scheduler cuts.
var confScenarios = map[string][]string{
	"committed": {"protect", "authorize", "lost-apply", "restart", "stable", "lose-db", "edit", "delete", "lost-close", "restart", "read-error", "release", "released"},
	"queued":    {"protect", "authorize", "queue-apply", "restart", "delete", "close", "release", "late-delivery"},
	"async":     {"protect", "delete", "async-close", "closing", "finish", "release"},
	"uid":       {"protect", "delete", "close", "release", "replace", "stale-uid"},
	"rv":        {"protect", "authorize", "apply", "delete", "close", "stale-rv", "release"},
}

type confStep struct{ events, plan, result string }

var confSteps = map[string]confStep{
	"protect":       {"Observe Submit", "Protect", "ok"},
	"authorize":     {events: "Authorize"},
	"apply":         {"Observe Submit DeliverApply ReceiveReply", "Apply", "poll"},
	"lost-apply":    {"Observe Submit DeliverApply LoseReply", "Apply", "lost"},
	"queue-apply":   {"Observe Submit", "Apply", "lost"}, // No delivery, hence no model reply yet.
	"late-delivery": {events: "DeliverApply LoseReply"},
	"restart":       {events: "Restart"},
	"stable":        {"Observe Submit", "Noop", "ok"},
	"lose-db":       {events: "LoseDatabase"},
	"edit":          {events: "EditSpec"},
	"delete":        {events: "Delete"},
	"close":         {"Observe Submit DeliverClose FinishClose ReceiveReply", "Close", "poll"},
	"lost-close":    {"Observe Submit DeliverClose FinishClose LoseReply", "Close", "lost"},
	"async-close":   {"Observe Submit DeliverClose ReceiveReply", "Close", "poll"},
	"closing":       {"Observe Submit", "Wait", "poll"},
	"finish":        {events: "FinishClose"},
	"read-error":    {"ReadFailed", "Noop", "read-error"},
	"release":       {"Observe Submit", "Release", "ok"},
	"released":      {"Observe Submit", "Noop", "ok"},
	"replace":       {events: "Replace"},
	"stale-uid":     {"StaleRead Submit", "Release", "rejected"},
	"stale-rv":      {"Observe EditSpec Submit", "Release", "rejected"},
}

var confGrant = workflow.Grant{
	Key:   workflow.Key{Owner: "request-a", Target: "operation-request-a"},
	Epoch: 1, Deadline: time.Unix(3600, 0).UTC(),
}

func confKey(k workflow.Key) string { return string(k.Owner) + "/" + k.Target }

// Each write entry is an attempt. Acknowledged means a successful reply,
// not necessarily a commit (asynchronous Close), or vice versa (lost reply).
type confCall struct {
	op, target, value                  string
	delivered, committed, acknowledged bool
}

type confProjection struct {
	owner, receipt                         string
	database, valid, held, queued, binding bool
}

type confBoundary struct {
	state         confProjection
	calls         []confCall
	result        string
	api, provider int // actual call cost, excluding fixture actions and readback
}

func confExpected(cmd string, before, after conformance.State) confBoundary {
	step := confSteps[cmd]
	b := confBoundary{result: step.result, state: confProjection{
		owner: after.Owner, receipt: after.Receipt, database: after.Database, valid: after.Valid,
		held: after.Owner != "Bare" && after.Owner != "Released", queued: after.Applying, binding: after.Receipt == "Applied",
	}}
	if step.plan == "" {
		return b
	}
	primary, operation := req.NamespacedName.String(), confKey(confGrant.Key)
	owner := before.Owner
	if cmd == "stale-uid" {
		owner = "Deleting" // cached old owner; the API holds Replacement
	}
	b.calls = append(b.calls, confCall{op: "Primary", target: primary, value: owner})
	b.api++
	if owner == "Bare" || owner == "Protected" {
		b.calls = append(b.calls, confCall{op: "Database", target: "default/db", value: "db-a"})
		b.api++
	}
	if owner == "Deleting" || owner == "Protected" {
		receipt := before.Receipt
		if cmd == "read-error" {
			receipt += "+error"
		}
		b.calls = append(b.calls, confCall{op: "Observe", target: operation, value: receipt})
		b.provider++
	}
	switch step.plan {
	case "Protect", "Release":
		freshness := "fresh"
		if cmd == "stale-uid" || cmd == "stale-rv" {
			freshness = cmd
		}
		b.calls = append(b.calls, confCall{"Patch", primary, freshness, true, freshness == "fresh", freshness == "fresh"})
		b.api++
	case "Apply":
		deliver := cmd != "queue-apply"
		b.calls = append(b.calls, confCall{op: "Current", target: operation, value: "issued"},
			confCall{"Apply", operation, "issued", deliver, deliver, cmd == "apply"})
		b.provider += 2
	case "Close":
		b.calls = append(b.calls, confCall{"Close", operation, "", true, cmd != "async-close", cmd != "lost-close"})
		b.provider++
	}
	return b
}

// Only project observable state. Plan, stale and reply are not registers in
// Go: check the decision's I/O, snapshot identity at Patch and wire outcome.
type confAdapter struct {
	t       *testing.T
	dir     string
	api     client.Client
	cache   client.Reader
	store   *workflow.Store
	queued  *workflow.Grant
	pending *workflow.Key
	pass    confBoundary
}

func (a *confAdapter) Reset(ctx context.Context) error {
	p := request()
	p.Finalizers = []string{sibling}
	*a = confAdapter{t: a.t, dir: a.t.TempDir(), api: fake.NewClientBuilder().WithObjects(p, database()).Build()}
	return a.Apply(ctx, "restart")
}

func (a *confAdapter) Apply(ctx context.Context, cmd string) error {
	a.pass = confBoundary{}
	switch cmd {
	case "restart":
		s, err := workflow.Open(a.dir, func() time.Time { return time.Unix(0, 0).UTC() })
		a.store = s
		return err
	case "authorize":
		return a.store.Authorize(ctx, confGrant)
	case "lose-db":
		return a.api.Delete(ctx, database())
	case "delete":
		return a.api.Delete(ctx, request())
	case "edit":
		return a.edit(ctx)
	case "replace":
		// Synthetic same-RV replacement, using the pre-release informer image.
		p := &corev1.ConfigMap{}
		if err := a.cache.Get(ctx, req.NamespacedName, p); err != nil {
			return err
		}
		p.UID = "request-b"
		a.api = fake.NewClientBuilder().WithObjects(p, database()).Build()
		return nil
	case "finish":
		if a.pending == nil {
			return errors.New("no accepted Close to finish")
		}
		err := a.store.Close(ctx, *a.pending)
		a.pending = nil
		return err
	case "late-delivery":
		if a.queued == nil {
			return errors.New("no Apply in transit")
		}
		err := a.store.Apply(ctx, *a.queued)
		a.queued = nil
		if !errors.Is(err, workflow.ErrClosed) {
			return fmt.Errorf("late Apply: want closed fence, got %v", err)
		}
		return nil
	}
	if confSteps[cmd].plan == "" {
		return fmt.Errorf("unmapped command %q", cmd)
	}
	c := &confClient{Client: a.api, a: a, cmd: cmd}
	if cmd == "stale-uid" {
		c.Client = cached{a.api, a.cache}
	}
	dst := &confReceiver{Provider: a.store, a: a, async: cmd == "async-close"}
	if a.pending != nil {
		dst.Provider = closing{a.store}
	}
	w := &wire{Provider: dst, loseReply: cmd == "lost-apply" || cmd == "lost-close"}
	if cmd == "queue-apply" {
		w.queue = new(workflow.Grant)
	}
	if cmd == "read-error" {
		w.readErr = io.ErrClosedPipe
	}
	res, err := controller(c, confProvider{w, dst}).Reconcile(ctx, req)
	a.pass.provider = len(w.calls)
	switch {
	case err == nil && res.IsZero():
		a.pass.result = "ok"
	case err == nil && res.RequeueAfter > 0:
		a.pass.result = "poll"
	case res.IsZero() && errors.Is(err, io.ErrUnexpectedEOF):
		a.pass.result = "lost"
	case res.IsZero() && errors.Is(err, io.ErrClosedPipe):
		a.pass.result = "read-error"
	case res.IsZero() && c.rejection != nil && errors.Is(err, c.rejection):
		a.pass.result = "rejected"
	case err != nil:
		return fmt.Errorf("unexpected reconcile error: %w", err)
	default:
		a.pass.result = "unexpected wake"
	}
	return nil
}

func (a *confAdapter) edit(ctx context.Context) error {
	p := &corev1.ConfigMap{}
	if err := a.api.Get(ctx, req.NamespacedName, p); err != nil {
		return err
	}
	p.Data = nil
	return a.api.Update(ctx, p)
}

func confOwner(p *corev1.ConfigMap) string {
	held := slices.Contains(p.Finalizers, finalizer.Name)
	switch {
	case p.UID == "request-b":
		return "Replacement"
	case p.UID != confGrant.Key.Owner:
		return "foreign"
	case !p.DeletionTimestamp.IsZero() && held:
		return "Deleting"
	case !p.DeletionTimestamp.IsZero():
		return "Released"
	case held:
		return "Protected"
	default:
		return "Bare"
	}
}

var confReceipts = [...]string{"Absent", "Granted", "Applied", "Revoked", "Closing", "Closed"}

func (a *confAdapter) Observe(ctx context.Context) (confBoundary, error) {
	b := a.pass
	p := &corev1.ConfigMap{}
	if err := a.api.Get(ctx, req.NamespacedName, p); err != nil {
		return b, err
	}
	db := &appsv1.StatefulSet{}
	err := a.api.Get(ctx, client.ObjectKeyFromObject(database()), db)
	if err != nil && !apierrors.IsNotFound(err) {
		return b, err
	}
	b.state.database = err == nil
	b.state.valid = p.Data["database"] == "db" && p.Data["databaseUID"] == "db-a"
	b.state.owner, b.state.held = confOwner(p), slices.Contains(p.Finalizers, finalizer.Name)
	if !slices.Contains(p.Finalizers, sibling) || p.Annotations["other"] != "untouched" {
		b.state.owner = "damaged metadata"
	}
	state, err := a.store.Observe(ctx, confGrant.Key)
	if err != nil {
		return b, err
	}
	b.state.receipt = confReceipts[state]
	if a.pending != nil {
		// Only the asynchronous seam has an intermediate receipt. It hasn't
		// called the atomic Store.Close yet; its original key is still Absent.
		if *a.pending != confGrant.Key || state != workflow.Absent {
			return b, errors.New("inconsistent asynchronous Close")
		}
		b.state.receipt = "Closing"
	}
	reg, found, err := a.store.Lookup(ctx, confGrant.Key)
	if err != nil {
		return b, err
	}
	if found && reg.Grant != confGrant || a.queued != nil && *a.queued != confGrant {
		return b, errors.New("unexpected registration or queued grant")
	}
	b.state.binding, b.state.queued = found, a.queued != nil
	return b, nil
}

// The observation path above bypasses these instruments and any lagging cache.
type confClient struct {
	client.Client
	a         *confAdapter
	cmd       string
	rejection error
}

func (c *confClient) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	b := &c.a.pass
	b.api++
	if err := c.Client.Get(ctx, key, obj, opts...); err != nil {
		return err
	}
	call := confCall{op: "Database", target: key.String(), value: string(obj.GetUID())}
	if p, ok := obj.(*corev1.ConfigMap); ok {
		call.op, call.value = "Primary", confOwner(p)
		if c.cmd == "release" {
			c.a.cache = fake.NewClientBuilder().WithObjects(p.DeepCopy()).Build()
		}
	}
	b.calls = append(b.calls, call)
	return nil
}

func (c *confClient) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	if c.cmd == "stale-rv" {
		if err := c.a.edit(ctx); err != nil {
			return err
		}
	}
	key := client.ObjectKeyFromObject(obj)
	live := &corev1.ConfigMap{}
	if err := c.a.api.Get(ctx, key, live); err != nil {
		return err
	}
	fresh := "fresh"
	switch uid, rv := live.UID == obj.GetUID(), live.ResourceVersion == obj.GetResourceVersion(); {
	case !uid && !rv:
		fresh = "both stale"
	case !uid:
		fresh = "stale-uid"
	case !rv:
		fresh = "stale-rv"
	}
	b := &c.a.pass
	b.api++
	err := c.Client.Patch(ctx, obj, patch, opts...)
	b.calls = append(b.calls, confCall{"Patch", key.String(), fresh, true, err == nil, err == nil})
	if err != nil && strings.Contains(err.Error(), "test failed") {
		c.rejection = err
	}
	return err
}

// The outer tap sees attempted calls and wire replies. Only the inner tap
// can attest to delivery; a queued Apply never reaches it during Reconcile.
type confProvider struct {
	*wire
	dst *confReceiver
}

func (p confProvider) Observe(ctx context.Context, k workflow.Key) (workflow.State, error) {
	state, err := p.wire.Observe(ctx, k)
	value := confReceipts[state]
	if err != nil {
		value += "+error"
	}
	p.dst.record(confCall{op: "Observe", target: confKey(k), value: value})
	return state, err
}

func confGrantValue(g workflow.Grant) string {
	if g == confGrant {
		return "issued"
	}
	return "other"
}

func (p confProvider) Current(ctx context.Context, k workflow.Key) (workflow.Grant, error) {
	g, err := p.wire.Current(ctx, k)
	p.dst.record(confCall{op: "Current", target: confKey(k), value: confGrantValue(g)})
	return g, err
}

func (p confProvider) Apply(ctx context.Context, g workflow.Grant) error {
	p.dst.effect = confCall{op: "Apply", target: confKey(g.Key), value: confGrantValue(g)}
	err := p.wire.Apply(ctx, g)
	if p.queue != nil {
		p.dst.a.queued = p.queue
	}
	return p.dst.reply(err)
}

func (p confProvider) Close(ctx context.Context, k workflow.Key) error {
	p.dst.effect = confCall{op: "Close", target: confKey(k)}
	return p.dst.reply(p.wire.Close(ctx, k))
}

type confReceiver struct {
	workflow.Provider
	a      *confAdapter
	async  bool
	effect confCall
}

func (r *confReceiver) record(call confCall) { r.a.pass.calls = append(r.a.pass.calls, call) }

func (r *confReceiver) reply(err error) error {
	r.effect.acknowledged = err == nil
	r.record(r.effect)
	return err
}

func (r *confReceiver) Apply(ctx context.Context, g workflow.Grant) error {
	r.effect.delivered = true
	before, err := r.a.store.Observe(ctx, g.Key)
	if err != nil {
		return err
	}
	err = r.Provider.Apply(ctx, g)
	r.effect.committed = err == nil && before != workflow.Applied
	return err
}

func (r *confReceiver) Close(ctx context.Context, k workflow.Key) error {
	r.effect.delivered = true
	if r.async {
		r.a.pending = &k
		return nil
	}
	err := r.Provider.Close(ctx, k)
	r.effect.committed = err == nil
	return err
}

func confCompare(cmd string, want, got confBoundary) conformance.Difference {
	diff := func(kind, op, field string) conformance.Difference {
		return conformance.Difference{Kind: kind, Operation: op, Field: field, Fault: cmd}
	}
	for i, w := range want.calls {
		if i == len(got.calls) {
			return diff("trace", w.op, "missing")
		}
		g := got.calls[i]
		switch {
		case w.op != g.op:
			return diff("trace", g.op, "order")
		case w.target != g.target:
			return diff("trace", g.op, "target")
		case w.value != g.value:
			return diff("observation", g.op, "value")
		case w.delivered != g.delivered:
			return diff("effect", g.op, "delivered")
		case w.committed != g.committed:
			return diff("effect", g.op, "committed")
		case w.acknowledged != g.acknowledged:
			return diff("effect", g.op, "acknowledged")
		}
	}
	switch {
	case len(got.calls) > len(want.calls):
		return diff("trace", got.calls[len(want.calls)].op, "unexpected")
	case want.result == "poll" && got.result == "ok":
		return diff("result", "Reconcile", "missing requeue")
	case got.result != want.result:
		return diff("result", "Reconcile", "wake/error")
	case got.state != want.state:
		return diff("projection", "Observe", "state")
	case got.api != want.api || got.provider != want.provider:
		return diff("cost", "Reconcile", "calls")
	}
	return conformance.Difference{}
}

func confProbe(t *testing.T, commands []string, states []conformance.State) conformance.Result {
	t.Helper()
	var adapter replay.Adapter[confBoundary] = &confAdapter{t: t}
	ctx := t.Context()
	at := 0
	for i := 0; i <= len(commands); i++ {
		cmd := "initial"
		before := states[at]
		if i != 0 {
			cmd = commands[i-1]
			step, ok := confSteps[cmd]
			if !ok || step.plan != "" && states[at+1].Plan != step.plan {
				t.Fatalf("%s: invalid expansion or unexpected model decision", cmd)
			}
			at += len(strings.Fields(step.events))
		}
		want := confExpected(cmd, before, states[at])
		var err error
		if i == 0 {
			err = adapter.Reset(ctx)
		} else {
			err = adapter.Apply(ctx, cmd)
		}
		if err != nil {
			t.Fatalf("INCONCLUSIVE at %d %s: %v", i, cmd, err)
		}
		got, err := adapter.Observe(ctx)
		if err != nil {
			t.Fatalf("INCONCLUSIVE observing %d %s: %v", i, cmd, err)
		}
		if d := confCompare(cmd, want, got); d != (conformance.Difference{}) {
			t.Logf("%d %s: want %+v, got %+v", i, cmd, want, got)
			return conformance.Result{Outcome: conformance.Diverged, Prefix: i, Difference: d}
		}
	}
	if at+1 != len(states) {
		t.Fatal("unconsumed model events")
	}
	return conformance.Result{Outcome: conformance.Matched, Prefix: len(commands)}
}

type confBaseline struct {
	states []conformance.State
	result conformance.Result
}

func TestConformanceReconcile(t *testing.T) {
	r := conformance.LoadFinalizer(t, "../..")
	names := []string{"committed", "queued", "async", "uid", "rv"}
	paths := make([][]string, len(names))
	passes, commands, events := 0, 0, 0
	for i, name := range names {
		for _, cmd := range confScenarios[name] {
			step := confSteps[cmd]
			paths[i] = append(paths[i], strings.Fields(step.events)...)
			commands++
			if step.plan != "" {
				passes++
			}
		}
		events += len(paths[i])
	}
	rows := r.Replay(t, paths)
	// Count distinct reference edges separately from grouped checkpoints.
	// A verified command end does not attest to every intermediate state.
	type edge struct {
		from  conformance.State
		event string
	}
	expanded := make(map[edge]bool)
	baselines := make(map[string]confBaseline, len(names))
	for i, name := range names {
		for j, event := range paths[i] {
			expanded[edge{rows[i][j], event}] = true
		}
		got := confProbe(t, confScenarios[name], rows[i])
		if got != (conformance.Result{Outcome: conformance.Matched, Prefix: len(confScenarios[name])}) {
			t.Fatalf("%s baseline: %+v", name, got)
		}
		baselines[name] = confBaseline{rows[i], got}
	}
	t.Logf("TESTED: %d scenarios, %d grouped model events, %d commands (%d Reconcile), %d/%d checkpoints matched including reset",
		len(names), events, commands, passes, commands+len(names), commands+len(names))
	t.Logf("grouped plans traverse %d/%d distinct reference edges; not intermediate implementation observations", len(expanded), len(r.States)*len(r.Events))
	file, pin := confGenerate(t, r)
	confMutations(t, baselines, file, pin)
}
