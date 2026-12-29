//go:build conformancepoc

package finalizer_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/reoring/go4t/cmd/go4t/testdata/conformance"
	"github.com/reoring/go4t/controller/finalizer"
	"github.com/reoring/go4t/controller/finalizer/policy"
	"github.com/reoring/go4t/controller/workflow"
	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/replay"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// Select a second schedule, not a new step function. Both successful Close
// and interruption at its entry remain possible. The resulting full report
// must also replay on the unmodified model with no scheduling assumptions.
const loopSchedule = `
//go4t:allowed atBoundary
func atBoundary(s State, e Event) Bool {
  match e {
    Observe => s.owner != Protected && s.plan == policy.Noop && !s.closing && !s.reply
    Submit => s.plan != policy.Noop
    Delete => s.owner == Protected
    Restart => s.plan == policy.Close
    DeliverClose => s.closing
    FinishClose => s.receipt == policy.Closing
    ReceiveReply => s.reply && s.receipt == policy.Closed
    _ => false
  }
}
`

func loopCLI(t *testing.T, r *conformance.Reference, source string, flags ...string) (verification.ProgressReport, []byte) {
	t.Helper()
	args := append([]string{"explore", source, "--progress", "Cleanup"}, flags...)
	out, err := exec.CommandContext(t.Context(), r.CLI, args...).CombinedOutput()
	var status *exec.ExitError
	var report verification.ProgressReport
	if !errors.As(err, &status) || status.ExitCode() != 1 || json.Unmarshal(out, &report) != nil ||
		report.Verdict != verify.Counterexample || report.Witness == nil || report.Property != "Cleanup" ||
		report.Mode != "none" || !slices.Equal(report.Alphabet, r.Events) {
		t.Fatalf("%v: expected Cleanup COUNTEREXAMPLE/1, got %v: %s", args, err, out)
	}
	return report, out
}

func loopSearch(t *testing.T, r *conformance.Reference, source string, flags ...string) verification.ProgressReport {
	t.Helper()
	search, raw := loopCLI(t, r, source, flags...)
	file := filepath.Join(t.TempDir(), "progress.json")
	must(t, os.WriteFile(file, raw, 0600))
	full, _ := loopCLI(t, r, r.Source, "--replay", file)
	a, b := search.Witness, full.Witness
	if full.Coverage != nil || a.PendingFrom != b.PendingFrom || !slices.Equal(a.Prefix, b.Prefix) || !slices.Equal(a.Loop, b.Loop) ||
		source == r.Source && (search.Subject != full.Subject || search.TraceDigest != full.TraceDigest) {
		t.Fatal("full-model replay changed the lasso or claimed graph coverage")
	}
	t.Logf("model only: %d states, %d transitions; original Cleanup --replay %s", search.Checked, search.Transitions, full.Verdict)
	return search
}

const loopRepeats = 3

type loopStep struct {
	command string
	events  []string
	calls   []string
}

// Match complete command expansions before touching the fixture. Observe at
// the last loop boundary belongs to the very pass that will make progress;
// the control continues it rather than silently inserting another read.
func loopPlan(t *testing.T, r *conformance.Reference, w temporal.Lasso) ([]loopStep, []conformance.State, conformance.Outcome, string) {
	t.Helper()
	if w.PendingFrom < 0 || w.PendingFrom > len(w.Prefix) || len(w.Loop) == 0 {
		return nil, nil, conformance.Invalid, "bad pending index or empty loop"
	}
	for _, part := range [][]string{w.Prefix, w.Loop} {
		for _, e := range part {
			if !slices.Contains(r.Events, e) {
				return nil, nil, conformance.Invalid, "unknown event: " + e
			}
		}
	}
	control := []string{"Submit", "DeliverClose", "FinishClose", "ReceiveReply", "Observe", "Submit"}
	path := slices.Concat(w.Prefix, slices.Repeat(w.Loop, loopRepeats), control)
	states := r.Replay(t, [][]string{path})[0]
	end := len(path) - len(control)
	if states[w.PendingFrom].Owner != "Deleting" {
		return nil, nil, conformance.Invalid, "missing trigger"
	}
	for i := w.PendingFrom; i <= end; i++ {
		if states[i].Owner == "Released" || states[i].Owner == "Replacement" {
			return nil, nil, conformance.Invalid, "goal reached in pending suffix"
		}
	}
	for i := len(w.Prefix); i < end; i += len(w.Loop) {
		if states[i] != states[i+len(w.Loop)] {
			return nil, nil, conformance.Invalid, "open model walk"
		}
	}
	// Consecutive delivery and completion can be grouped. Only a demand
	// for an intervening operation needs the unavailable Store checkpoint.
	for i, event := range path[:end] {
		s := states[i]
		switch {
		case s.Receipt == "Closing" && event != "FinishClose":
			return nil, nil, conformance.Inconclusive, "Store.Close has no Closing checkpoint for " + event + " before FinishClose"
		case s.Closing && event != "DeliverClose":
			return nil, nil, conformance.Inconclusive, "synchronous wire has no queued Close checkpoint for " + event + " before DeliverClose"
		case s.Plan == "Noop" && event == "Submit":
			return nil, nil, conformance.Inconclusive, "no standalone Submit without a Reconcile observation"
		case (s.Plan == "Release" || s.Plan == "Close") && (event == "Observe" || event == "ReadFailed"):
			return nil, nil, conformance.Inconclusive, "Reconcile cannot take " + event + " between Observe and " + s.Plan
		}
	}
	steps := []loopStep{
		{"protect", []string{"Observe", "Submit"}, []string{"live", "patch"}},
		{"delete", []string{"Delete"}, []string{"delete"}},
	}
	for range loopRepeats {
		steps = append(steps, loopStep{"cut", []string{"Observe", "Restart"}, []string{"observe", "attempt", "restart"}})
	}
	steps = append(steps,
		loopStep{"close", []string{"Observe", "Submit", "DeliverClose", "FinishClose", "ReceiveReply"}, []string{"observe", "attempt", "close", "ack", "poll"}},
		loopStep{"release", []string{"Observe", "Submit"}, []string{"observe", "patch"}})
	i := 0
	for _, step := range steps {
		j := i + len(step.events)
		if j > len(path) || !slices.Equal(path[i:j], step.events) {
			return nil, nil, conformance.Inconclusive, fmt.Sprintf("no atomic Reconcile mapping at %d: need %v, have %v", i, step.events, path[i:min(j, len(path))])
		}
		i = j
	}
	if i != len(path) || states[end].Plan != "Close" || states[i].Owner != "Released" {
		return nil, nil, conformance.Inconclusive, "no matching Close-to-Release continuation"
	}
	return steps, states, "", ""
}

// External projection only. A retained sibling makes Released distinguishable
// from disappearance. Never infer plan, stale, in-flight bits or reply from it.
type loopView struct {
	owner, rv string
	receipt   workflow.State
	bound     bool
}

type loopFixture struct {
	t       *testing.T
	api     client.Client
	store   *workflow.Store
	dir     string
	key     workflow.Key
	calls   []string
	atClose *loopView
}

func (a *loopFixture) Reset(ctx context.Context) error {
	p := request()
	p.Finalizers = []string{sibling}
	a.api = fake.NewClientBuilder().WithObjects(p, database()).Build()
	a.key, a.dir = finalizer.Key(p.UID), a.t.TempDir()
	a.store = open(a.t, a.dir)
	a.atClose, a.calls = nil, nil
	return ctx.Err()
}

func (a *loopFixture) Observe(ctx context.Context) (loopView, error) {
	p := &corev1.ConfigMap{}
	if err := a.api.Get(ctx, req.NamespacedName, p); err != nil {
		return loopView{}, err
	}
	if p.UID != a.key.Owner || p.ResourceVersion == "" || p.Annotations["other"] != "untouched" ||
		!slices.Equal(p.Finalizers, []string{sibling}) && !slices.Equal(p.Finalizers, []string{sibling, finalizer.Name}) {
		return loopView{}, errors.New("unexpected primary identity or metadata")
	}
	owner := "Bare"
	if !p.DeletionTimestamp.IsZero() {
		owner = "Released"
		if len(p.Finalizers) == 2 {
			owner = "Deleting"
		}
	} else if len(p.Finalizers) == 2 {
		owner = "Protected"
	}
	s, err := a.store.Observe(ctx, a.key)
	if err != nil {
		return loopView{}, err
	}
	_, found, err := a.store.Lookup(ctx, a.key)
	return loopView{owner, p.ResourceVersion, s, found}, err
}

// The interruption is at Provider.Close entry, after an authoritative read
// but before forwarding anything to the wire. Unwind only our own cut; don't
// return a fake receipt/error or resume execution of the interrupted pass.
type loopProvider struct {
	*wire
	fixture *loopFixture
	cut     bool
}

func (p *loopProvider) Observe(ctx context.Context, k workflow.Key) (workflow.State, error) {
	if k != p.fixture.key {
		return 0, errors.New("wrong observation target")
	}
	return p.wire.Observe(ctx, k)
}

func (p *loopProvider) Close(ctx context.Context, k workflow.Key) error {
	if k != p.fixture.key {
		return errors.New("wrong Close target")
	}
	p.calls = append(p.calls, "attempt")
	v, err := p.fixture.Observe(ctx)
	if err != nil {
		return err
	}
	p.fixture.atClose = &v
	if p.cut {
		panic(p)
	}
	if err := p.wire.Close(ctx, k); err != nil {
		return err
	}
	p.calls = append(p.calls, "ack")
	return nil
}

func (a *loopFixture) Apply(ctx context.Context, command string) error {
	a.atClose = nil
	switch command {
	case "delete":
		a.calls = []string{"delete"}
		return a.api.Delete(ctx, stored(a.t, a.api, sibling, finalizer.Name))
	case "protect", "cut", "close", "release":
	default:
		return fmt.Errorf("unknown loop command %q", command)
	}
	w := &wire{Provider: a.store}
	p := &loopProvider{w, a, command == "cut"}
	r := controller(patchRecorder{a.api, w}, p)
	r.Live = func(ctx context.Context, c client.Reader, obj *corev1.ConfigMap) (policy.Gate, error) {
		w.calls = append(w.calls, "live")
		return databaseGate(ctx, c, obj)
	}
	defer func() {
		if v := recover(); v != nil {
			if v != p {
				panic(v)
			}
			a.store = open(a.t, a.dir)
			w.calls = append(w.calls, "restart")
		}
		a.calls = w.calls
	}()
	result, err := r.Reconcile(ctx, req)
	if result.RequeueAfter > 0 {
		w.calls = append(w.calls, "poll")
	} else if !result.IsZero() {
		return errors.New("unexpected reconcile result")
	}
	return err
}

func loopExecute(t *testing.T, steps []loopStep, states []conformance.State) {
	t.Helper()
	ctx := t.Context()
	fixture := &loopFixture{t: t}
	// Grouping model events is deliberately not replay.Run's 1:1 contract.
	var adapter replay.Adapter[loopView] = fixture
	must(t, adapter.Reset(ctx))
	check := func(i int, v loopView) {
		t.Helper()
		s := states[i]
		if v.owner != s.Owner || v.bound || !(v.receipt == workflow.Absent && s.Receipt == "Absent" || v.receipt == workflow.Closed && s.Receipt == "Closed") {
			t.Fatalf("DIVERGED at %d: owner=%s receipt=%d bound=%t, want %s/%s unbound", i, v.owner, v.receipt, v.bound, s.Owner, s.Receipt)
		}
	}
	before, err := adapter.Observe(ctx)
	must(t, err)
	check(0, before)
	i := 0
	for _, step := range steps {
		must(t, adapter.Apply(ctx, step.command))
		if !slices.Equal(fixture.calls, step.calls) {
			t.Fatalf("DIVERGED %s: calls=%v, want %v", step.command, fixture.calls, step.calls)
		}
		if step.command == "cut" || step.command == "close" {
			if fixture.atClose == nil || *fixture.atClose != before {
				t.Fatalf("%s: missing or changed pre-send observation", step.command)
			}
			check(i+1, *fixture.atClose)
		}
		i += len(step.events)
		after, err := adapter.Observe(ctx)
		must(t, err)
		check(i, after)
		if (step.command == "cut" || step.command == "close") && after.rv != before.rv {
			t.Fatalf("DIVERGED %s: primary changed", step.command)
		}
		t.Logf("Go %s %v: %v -> %s/%s", step.command, step.events, fixture.calls, after.owner, states[i].Receipt)
		before = after
	}
	t.Logf("%s: %d finite interruptions before send, %d commands including goal control; Closed then Released. Projection only, not Go closure, divergence or fairness", verify.Tested, loopRepeats, len(steps))
}

func TestTemporalConformanceCleanup(t *testing.T) {
	r := conformance.LoadFinalizer(t, "../..")
	full := loopSearch(t, r, r.Source, "--suggest-fairness")
	if full.Checked != uint64(len(r.States)) || full.Transitions != full.Checked*uint64(len(r.Events)) || full.Suggestion == nil || len(full.Suggestion.Weakened) != 4 {
		t.Fatal("incomplete Cleanup search or weakening witnesses")
	}
	reject := func(name string, w temporal.Lasso, want conformance.Outcome) {
		t.Helper()
		_, _, outcome, why := loopPlan(t, r, w)
		t.Logf("%s: prefix=%v pending_from=%d loop=%v: %s %s", name, w.Prefix, w.PendingFrom, w.Loop, outcome, why)
		if outcome != want {
			t.Fatalf("%s: got %s, want %s", name, outcome, want)
		}
	}
	reject("default", full.Witness.Lasso, conformance.Inconclusive)
	for _, weak := range full.Suggestion.Weakened {
		reject(weak.Action+" -> "+weak.To, weak.Witness.Lasso, conformance.Inconclusive)
	}

	dir := t.TempDir()
	must(t, os.CopyFS(dir, os.DirFS(r.Source)))
	file := filepath.Join(dir, "lifecycle.gt")
	body, err := os.ReadFile(file)
	must(t, err)
	must(t, os.WriteFile(file, append(body, loopSchedule...), 0600))
	w := loopSearch(t, r, dir).Witness.Lasso
	t.Logf("pre-send schedule: prefix=%v pending_from=%d loop=%v", w.Prefix, w.PendingFrom, w.Loop)
	steps, states, outcome, why := loopPlan(t, r, w)
	if outcome != "" {
		t.Fatalf("%s: %s", outcome, why)
	}
	loopExecute(t, steps, states)

	bad := w
	bad.PendingFrom = 0
	reject("no trigger", bad, conformance.Invalid)
	bad = w
	bad.Loop = nil
	reject("empty", bad, conformance.Invalid)
	bad.Loop = []string{"ReadFailed", "unknown"}
	reject("unknown suffix", bad, conformance.Invalid)
	bad.Loop = []string{"Submit", "Observe"} // Same projection, but now a Close is in flight.
	reject("projection-only closure", bad, conformance.Invalid)
	bad.Loop = []string{"ReadFailed", "Observe"}
	reject("no second read between observation and submission", bad, conformance.Inconclusive)
}
