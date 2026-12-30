package replay_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/replay"
	"github.com/reoring/go4t/verify"
	c "github.com/reoring/go4t/verify/conformance"
)

// The model permits one conditional write, then only stable self-loops.
func writeSuite(t *testing.T) (*c.Suite, replay.Plan[c.Observation]) {
	t.Helper()
	m := c.Model[bool]{
		Events:  []string{"write", "stable"},
		Allowed: func(ready bool, event int) bool { return ready == (event == 1) },
		Step:    func(bool, int) bool { return true },
		Observe: func(ready bool) c.Fields { return c.Fields{"ready": strconv.FormatBool(ready)} },
		Checkpoints: func(_ bool, event int, _ bool) ([]c.Mark, *uint64) {
			marks := []c.Mark{{Kind: c.Read, Name: "UID", Value: "current"}, {Kind: c.Read, Name: "RV", Value: "current"}}
			if event == 0 {
				marks = append(marks, c.Mark{Kind: c.Effect, Name: "Patch", Target: "owner", Stage: "committed"})
			}
			limit := uint64(len(marks))
			return marks, &limit
		},
	}
	g := c.Generate(context.Background(), m, c.Identity{Name: "sync", Subject: contract.Fingerprint("sync"), Tool: "test-1"}, c.Limits{Depth: -1})
	if g.Verdict != verify.Exhaustive {
		t.Fatal(g.Reason)
	}
	return g.Suite, replay.Plan[c.Observation]{
		Test: "sync", TargetBuild: "writer-1", AdapterBuild: "fixture-1", PlanBuild: "plan-1",
		SuiteDigest: g.Suite.Digest, Commands: m.Events, Timeout: time.Second,
		Project: func(o c.Observation) (c.Observation, error) { return o, nil },
	}
}

// Unlike the model, the fixture writes according to stored state, not the
// label. A dropped reply drives a second pass against the committed state.
type writeFixture struct {
	ready   bool
	resets  int
	applied []string
	marks   []c.Mark
	calls   uint64
	fail    error
	stall   bool
}

func (f *writeFixture) Reset(ctx context.Context) error {
	f.resets++
	if f.stall {
		if _, ok := ctx.Deadline(); !ok {
			return errors.New("missing deadline")
		}
		<-ctx.Done() // even if Reset returns nil, its result is too late
	}
	f.ready, f.marks, f.calls = false, nil, 0
	return nil
}

func (f *writeFixture) Apply(_ context.Context, cmd string) error {
	f.applied = append(f.applied, cmd)
	if f.fail != nil {
		return f.fail
	}
	f.marks, f.calls = nil, 0
	if cmd == "idle" {
		return nil
	}
	pass := func() {
		for _, name := range []string{"UID", "RV"} {
			f.marks = append(f.marks, c.Mark{Kind: c.Read, Name: name, Value: "current"})
		}
		if !f.ready {
			f.ready = true
			f.marks = append(f.marks, c.Mark{Kind: c.Effect, Name: "Patch", Target: "owner", Stage: "committed"})
		}
		f.calls = uint64(len(f.marks))
	}
	pass()
	if cmd == "retry" {
		pass()
		f.marks = append(f.marks, c.Mark{Kind: c.Effect, Name: "Reply", Stage: "lost"})
	}
	return nil
}

func (f *writeFixture) Observe(context.Context) (c.Observation, error) {
	calls := f.calls
	return c.Observation{State: c.Fields{"ready": strconv.FormatBool(f.ready), "raw": "private"}, Marks: slices.Clone(f.marks), Cost: &calls}, nil
}

func assertPrivate(t *testing.T, r replay.ConformanceResult) {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil || strings.Contains(string(b), "private") {
		t.Fatalf("unsafe report: %s, %v", b, err)
	}
}

func TestConformTransitionCover(t *testing.T) {
	s, p := writeSuite(t)
	f := new(writeFixture)
	r, err := replay.Conform(context.Background(), s, p, f, nil)
	want := replay.Coverage{Model: s.Counts, Mapped: 2, Traversed: 2, Observed: 2, Matched: 2, Traces: 1, Commands: 2, Checkpoints: 3, Reads: 4, Effects: 1}
	if err != nil || r.Outcome != replay.Matched || r.Verdict != verify.Tested || r.Coverage != want || r.Prefix != 2 || r.SuiteDigest != s.Digest {
		t.Fatalf("cover: %+v, %v", r, err)
	}
	assertPrivate(t, r)
	// Repeating a self-loop and adding a reset checkpoint must not inflate
	// edge coverage or change the subject of the comparison.
	again, err := replay.Conform(context.Background(), s, p, f, [][]string{{}, {"write", "stable", "stable"}})
	want.Traces, want.Commands, want.Checkpoints, want.Reads = 2, 3, 5, 6
	if err != nil || again.Outcome != replay.Matched || again.Coverage != want || again.Trace != 1 || again.Prefix != 3 ||
		again.Subject != r.Subject || again.TraceDigest == r.TraceDigest || f.resets != 3 {
		t.Fatalf("repeated edge: %+v, %v", again, err)
	}
}

func TestConformFirstDifference(t *testing.T) {
	s, p := writeSuite(t)
	for _, tc := range []struct {
		name, kind, operation string
		prefix                int
		change                func(*c.Observation)
	}{
		{"initial", "STATE_MISMATCH", "", 0, func(o *c.Observation) { o.State["ready"] = "private" }},
		{"missing read", "MISSING_OBSERVATION", "UID", 1, func(o *c.Observation) { o.Marks = o.Marks[1:] }},
		{"stale UID", "OBSERVATION_MISMATCH", "UID", 1, func(o *c.Observation) { o.Marks[0].Value = "private" }},
		{"stale RV", "OBSERVATION_MISMATCH", "RV", 1, func(o *c.Observation) { o.Marks[1].Value = "private" }},
		{"write before read", "ORDER_MISMATCH", "RV", 1, func(o *c.Observation) { o.Marks[1], o.Marks[2] = o.Marks[2], o.Marks[1] }},
		{"wrong owner", "WRONG_TARGET", "Patch", 1, func(o *c.Observation) { o.Marks[2].Target = "private" }},
		{"ack only", "STAGE_MISMATCH", "Patch", 1, func(o *c.Observation) { o.Marks[2].Stage = "acknowledged" }},
		{"stable cost", "COST_REGRESSION", "stable", 2, func(o *c.Observation) { *o.Cost = 3 }},
		{"stable write", "UNEXPECTED_EFFECT", "stable", 2, func(o *c.Observation) {
			o.Marks = append(o.Marks, c.Mark{Kind: c.Effect, Name: "private-write", Value: "private"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := new(writeFixture)
			p.Project = func(o c.Observation) (c.Observation, error) {
				if len(f.applied) == tc.prefix {
					tc.change(&o)
				}
				return o, nil
			}
			r, err := replay.Conform(context.Background(), s, p, f, [][]string{{"write", "stable", "stable"}, {"write"}})
			if err != nil || r.Outcome != replay.Diverged || r.Verdict != "" || r.Difference.Kind != tc.kind || r.Difference.Operation != tc.operation ||
				r.Prefix != tc.prefix || r.Coverage.Observed != tc.prefix || r.Coverage.Matched != max(0, tc.prefix-1) || len(f.applied) != tc.prefix || f.resets != 1 {
				t.Fatalf("first divergence: %+v, %v", r, err)
			}
			assertPrivate(t, r)
		})
	}
}

func TestConformFrozenGroups(t *testing.T) {
	s, p := writeSuite(t)
	p.Commands = []string{"retry", "idle"}
	path := []string{"retry", "idle"}
	paths := [][]string{path, path}
	limit := uint64(5)
	x := replay.Expansion{Events: []string{"write", "stable"}, Fault: "drop", Cost: &limit, Additional: []c.Mark{{Kind: c.Effect, Name: "Reply", Stage: "lost"}}}
	p.Expand = func(_ int, cmd string) (replay.Expansion, bool) {
		if cmd == "retry" {
			return x, true
		}
		return replay.Expansion{}, true
	}
	run := func() replay.ConformanceResult {
		t.Helper()
		r, err := replay.Conform(context.Background(), s, p, new(writeFixture), paths)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	control := run()
	want := replay.Coverage{Model: s.Counts, Mapped: 2, Traversed: 2, Traces: 2, Commands: 4, Checkpoints: 6, Reads: 8, Effects: 4, Faults: 2}
	if control.Outcome != replay.Matched || control.Coverage != want {
		t.Fatalf("grouped checks claimed intermediate observations: %+v", control)
	}
	x.Fault = "other"
	other := run()
	if other.Subject != control.Subject || other.TraceDigest == control.TraceDigest {
		t.Fatalf("unbound fault: %+v", other)
	}
	x.Fault, limit = "drop", 4
	tight := run()
	if tight.TraceDigest == control.TraceDigest || tight.Outcome != replay.Diverged || tight.Difference.Kind != "COST_REGRESSION" || tight.Difference.Fault != "drop" {
		t.Fatalf("unbound group budget: %+v", tight)
	}
	limit = 5
	p.Expand = func(_ int, cmd string) (replay.Expansion, bool) {
		if cmd == "retry" {
			// All caller-owned inputs, including aliased path slices, must
			// be fixed before even the first expansion callback.
			path[1], paths[1], p.Commands[1] = "unknown", nil, "unknown"
			s.Rows[0].State["ready"], s.Rows[1].State["ready"] = "true", "false"
			s.Rows[0].Edges[0].Marks[0].Name, s.Alphabet[0] = "bad", "bad"
			return x, true
		}
		x.Events[0], x.Additional[0].Stage, limit = "bad", "ack", 0
		return replay.Expansion{}, true
	}
	if frozen := run(); frozen != control {
		t.Fatalf("callback changed frozen request: %+v", frozen)
	}
}

func TestConformBadTailNeverResets(t *testing.T) {
	s, p := writeSuite(t)
	tooMany := uint64(4)
	for _, tc := range []struct {
		last string
		x    replay.Expansion
		ok   bool
	}{
		{"unknown", replay.Expansion{}, true},
		{"stable", replay.Expansion{}, false},
		{"stable", replay.Expansion{Events: []string{"stable", "missing"}}, true},
		{"stable", replay.Expansion{Events: []string{"write"}}, true},
		{"stable", replay.Expansion{Events: []string{"stable"}, Cost: &tooMany}, true},
	} {
		p.Expand = func(_ int, cmd string) (replay.Expansion, bool) {
			if cmd == "write" {
				return replay.Expansion{Events: []string{cmd}}, true
			}
			return tc.x, tc.ok
		}
		f := &writeFixture{fail: c.ErrRejected}
		r, err := replay.Conform(context.Background(), s, p, f, [][]string{{"write"}, {"write", tc.last}})
		if err == nil || r.Outcome != replay.Invalid || r.Verdict != "" || r.SuiteDigest != s.Digest || r.Subject == "" || f.resets != 0 {
			t.Fatalf("bad tail reached fixture: %+v, %v", r, err)
		}
	}
	for _, paths := range [][][]string{nil, {}} {
		f := new(writeFixture)
		r, err := replay.Conform(context.Background(), s, p, f, paths)
		if err == nil || r.Outcome != replay.Invalid || f.resets != 0 {
			t.Fatalf("guessed a nonidentity trace: %+v, %v", r, err)
		}
	}
}

func TestConformDeadline(t *testing.T) {
	s, p := writeSuite(t)
	p.Timeout = time.Millisecond
	f := &writeFixture{stall: true}
	r, err := replay.Conform(context.Background(), s, p, f, nil)
	if !errors.Is(err, context.DeadlineExceeded) || r.Outcome != replay.Inconclusive || r.Verdict != "" || r.Coverage.Checkpoints != 0 || len(f.applied) != 0 {
		t.Fatalf("late reset accepted: %+v, %v", r, err)
	}
}

func TestConformUnavailableAndRejected(t *testing.T) {
	s, p := writeSuite(t)
	for _, cause := range []error{c.ErrRejected, c.ErrUnavailable} {
		f := &writeFixture{fail: fmt.Errorf("private: %w", cause)}
		r, err := replay.Conform(context.Background(), s, p, f, nil)
		if len(f.applied) != 1 || r.Prefix != 1 || r.Verdict != "" || r.Coverage.Traversed != 0 || r.Coverage.Checkpoints != 1 {
			t.Fatalf("retried or counted a failed command: %+v, %v", r, err)
		}
		if cause == c.ErrRejected {
			if err != nil || r.Outcome != replay.Diverged || r.Difference.Kind != "INPUT_REJECTED" || r.Difference.Operation != "write" {
				t.Fatalf("missed refusal: %+v, %v", r, err)
			}
		} else if !errors.Is(err, cause) || r.Outcome != replay.Inconclusive {
			t.Fatalf("unavailable: %+v, %v", r, err)
		}
		assertPrivate(t, r)
	}
	for _, mode := range []string{"state", "cost", "cancel"} {
		ctx, cancel := context.WithCancel(context.Background())
		f := new(writeFixture)
		p.Project = func(o c.Observation) (c.Observation, error) {
			if len(f.applied) == 1 {
				switch mode {
				case "state":
					delete(o.State, "ready")
				case "cost":
					o.Cost = nil
				case "cancel":
					cancel()
				}
			}
			return o, nil
		}
		r, err := replay.Conform(ctx, s, p, f, nil)
		cancel()
		want := c.ErrUnavailable
		if mode == "cancel" {
			want = context.Canceled
		}
		if !errors.Is(err, want) || r.Outcome != replay.Inconclusive || r.Verdict != "" || r.Coverage.Traversed != 1 || r.Coverage.Observed != 0 || len(f.applied) != 1 {
			t.Fatalf("%s: %+v, %v", mode, r, err)
		}
	}
}
