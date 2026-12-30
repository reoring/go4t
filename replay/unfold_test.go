package replay_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/replay"
	"github.com/reoring/go4t/verify"
	c "github.com/reoring/go4t/verify/conformance"
	"github.com/reoring/go4t/verify/temporal"
)

// Begin enters a pending retry. Observing and interrupting changes the
// internal row twice but never changes the externally visible pending bit.
func unfoldReports(t *testing.T, deadlock bool) (temporal.Model[int], []byte, []byte) {
	t.Helper()
	m := temporal.Model[int]{
		Names:   []string{"Begin", "Observe", "Restart"},
		Allowed: func(s, e int) bool { return s == e && (!deadlock || s == 0) },
		Step:    func(s, _ int) int { return 1 + s%2 },
		Trigger: func(s int) bool { return s == 1 },
		Goal:    func(int) bool { return false },
	}
	// Fixed v0.10 wire vectors for the two possible loops in this fixture.
	loop := contract.Fingerprint("Observe", "Restart")
	if deadlock {
		loop = contract.Fingerprint(temporal.Terminal)
	}
	subject := contract.Fingerprint("retry search", strconv.FormatBool(deadlock))
	r := verification.ProgressReport{
		Property: "Retry", Mode: "none", Subject: subject, Alphabet: m.Names, Candidates: m.Names,
		TraceDigest: contract.Fingerprint("go4t-progress-lasso-v1", subject, "", "1", contract.Fingerprint("Begin"), loop,
			"Retry", "none", "", "Begin", "Observe", "Restart", "", "Begin", "Observe", "Restart", "", ""),
	}
	opts := temporal.Options{Depth: -1, Candidates: m.Names}
	run := func() []byte {
		r.Result = temporal.Check(m, opts)
		if r.Verdict != verify.Counterexample || r.Witness == nil {
			t.Fatalf("expected retry loop: %+v", r.Result)
		}
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	source := run()
	opts.Replay = &r.Witness.Lasso
	return m, source, run()
}

func unfoldPlan(t *testing.T, m temporal.Model[int]) (*c.Suite, replay.Plan[bool]) {
	t.Helper()
	pending := func(b bool) c.Fields { return c.Fields{"pending": strconv.FormatBool(b)} }
	id := c.Identity{Name: "Retry", Tool: "tool-1", Subject: contract.Fingerprint("retry suite")}
	g := c.Generate(context.Background(), c.Model[int]{
		Events: m.Names, Allowed: m.Allowed, Step: m.Step,
		Observe: func(s int) c.Fields { return pending(s != 0) },
	}, id, c.Limits{Depth: -1})
	if g.Verdict != verify.Exhaustive || g.Suite == nil {
		t.Fatalf("retry suite: %+v", g)
	}
	return g.Suite, replay.Plan[bool]{
		Test: "TestRetry", TargetBuild: "retry-1", AdapterBuild: "fixture-1", PlanBuild: "cuts-1",
		SuiteDigest: g.Suite.Digest, ProgressSubject: contract.Fingerprint("retry search", strconv.FormatBool(!m.Allowed(1, 1))),
		Commands: []string{"begin", "cut"}, Timeout: time.Second,
		Expand: func(s int, cmd string) (replay.Expansion, bool) {
			if cmd == "begin" {
				return replay.Expansion{Events: []string{"Begin"}}, s == 0
			}
			return replay.Expansion{Events: []string{"Observe", "Restart"}, Fault: "interrupt"}, s == 1
		},
		Project: func(b bool) (c.Observation, error) { return c.Observation{State: pending(b)}, nil },
	}
}

type retryFixture struct {
	pending bool
	cuts    int
	loseAt  int
}

func (f *retryFixture) Reset(context.Context) error {
	f.pending, f.cuts = false, 0
	return nil
}

func (f *retryFixture) Apply(_ context.Context, cmd string) error {
	if cmd == "begin" {
		f.pending = true
	} else {
		f.cuts++
		if f.cuts == f.loseAt {
			f.pending = false
		}
	}
	return nil
}

func (f *retryFixture) Observe(context.Context) (bool, error) { return f.pending, nil }

func TestUnfoldFiniteInterruptions(t *testing.T) {
	m, search, confirmed := unfoldReports(t, false)
	s, p := unfoldPlan(t, m)
	path := []string{"begin", "cut", "cut"}
	u, err := replay.Unfold(s, p, search, confirmed, path, 2)
	path[1] = "begin"
	if err != nil || u.Outcome != replay.Prepared || !slices.Equal(u.Commands, []string{"begin", "cut", "cut"}) ||
		u.Repeats != 2 || u.SuiteDigest != s.Digest || u.ProgressSubject != p.ProgressSubject ||
		!contract.ValidSHA256(u.TraceDigest) || !bytes.Contains(search, []byte(u.TraceDigest)) {
		t.Fatalf("preflight: %+v, %v", u, err)
	}
	for _, tc := range []struct {
		loseAt  int
		outcome replay.Outcome
		verdict verify.Verdict
	}{{0, replay.Matched, verify.Tested}, {2, replay.Diverged, ""}} {
		f := &retryFixture{loseAt: tc.loseAt}
		r, err := replay.Conform(context.Background(), s, p, f, [][]string{u.Commands})
		if err != nil || r.Outcome != tc.outcome || r.Verdict != tc.verdict || r.Subject != u.Subject || f.cuts != 2 {
			t.Fatalf("interruptions (lose at %d): %+v, %v", tc.loseAt, r, err)
		}
	}
}

func TestConformLoopFreezesBeforeReset(t *testing.T) {
	m, search, confirmed := unfoldReports(t, false)
	s, p := unfoldPlan(t, m)
	path := []string{"begin", "cut", "cut"}
	expand := p.Expand
	var calls int
	p.Expand = func(row int, cmd string) (replay.Expansion, bool) {
		calls++
		// Reuse caller-owned inputs during expansion. Neither the finite
		// path nor the reference comparison may change after validation.
		path[2], p.Commands[1], s.Rows[1].State["pending"] = "begin", "begin", "false"
		if calls > 2 {
			return replay.Expansion{}, false
		}
		return expand(row, cmd)
	}
	f := new(retryFixture)
	u, r, err := replay.ConformLoop(context.Background(), s, p, f, search, confirmed, path, 2)
	if err != nil || u.Outcome != replay.Prepared || r.Outcome != replay.Matched || r.Verdict != verify.Tested ||
		r.Subject != u.Subject || r.SuiteDigest != p.SuiteDigest || r.Coverage.Model != s.Counts || f.cuts != 2 {
		t.Fatalf("frozen replay: %+v, %+v, %v", u, r, err)
	}
}

func TestUnfoldRejectsIncompleteOrOpenEvidence(t *testing.T) {
	m, search, confirmed := unfoldReports(t, false)
	s, p := unfoldPlan(t, m)
	reject := func(a, b []byte, repeats int) {
		t.Helper()
		p.Expand = func(int, string) (replay.Expansion, bool) {
			t.Fatal("invalid evidence reached adapter")
			return replay.Expansion{}, false
		}
		f := &retryFixture{cuts: -1}
		u, r, err := replay.ConformLoop(context.Background(), s, p, f, a, b, []string{"begin", "cut"}, repeats)
		if err == nil || u.Outcome != replay.Invalid || u.Commands != nil || r.Verdict != "" || f.cuts != -1 {
			t.Fatalf("invalid input: %+v, %+v, %v", u, r, err)
		}
	}
	reject(search, search, 1)
	reject(confirmed, confirmed, 1)
	reject(search, confirmed, math.MaxInt)
	reject(bytes.Replace(search, []byte(`"trigger_reachable":true`), []byte(`"trigger_reachable":false`), 1), confirmed, 1)
	reject(bytes.Replace(search, []byte(`"Observe","Restart"]`), []byte(`"Observe","Observe"]`), 1), confirmed, 1)
	for _, field := range []string{`"pending_from":1,`, `,"taken":0`, `"checked":0,`} {
		reject(search, bytes.Replace(confirmed, []byte(field), nil, 1), 1)
	}
	p.ProgressSubject = contract.Fingerprint("different search")
	reject(search, confirmed, 1)
	// Same alphabet, counts and projections, but Restart now leaves the
	// internal observation outstanding instead of returning to the loop row.
	m.Step = func(s, _ int) int { return min(s+1, 2) }
	s, p = unfoldPlan(t, m)
	reject(search, confirmed, 1)
}

func TestUnfoldUnavailableBoundaries(t *testing.T) {
	m, search, confirmed := unfoldReports(t, false)
	s, p := unfoldPlan(t, m)
	unavailable := func(path ...string) {
		t.Helper()
		u, err := replay.Unfold(s, p, search, confirmed, path, 1)
		if !errors.Is(err, c.ErrUnavailable) || u.Outcome != replay.Inconclusive || u.Commands != nil {
			t.Fatalf("unavailable path %v: %+v, %v", path, u, err)
		}
	}
	unavailable("cut")
	unavailable("begin")
	unavailable("begin", "cut", "cut")
	unavailable("begin", "observe", "restart")
	m, search, confirmed = unfoldReports(t, true)
	s, p = unfoldPlan(t, m)
	unavailable("begin") // @terminal cannot be silently discarded.
}
