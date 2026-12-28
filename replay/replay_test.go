package replay_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/replay"
	"github.com/reoring/go4t/verify"
)

// A delayed request captures its grant at send time. Only the receiver
// decides whether to accept it; the test reads back the committed value.
type receiver struct {
	guarded bool
	minimum int
	stored  int
}

func (r *receiver) write(grant int) {
	if !r.guarded || grant >= r.minimum {
		r.stored = grant
	}
}

type readback struct{ minimum, stored int }

func violation(v readback) string {
	if v.stored != 0 && v.stored < v.minimum {
		return "safe"
	}
	return ""
}

type delayed struct {
	receiver
	grant    int
	pending  func()
	resets   int
	applied  []string
	observed []readback
}

func (d *delayed) Reset(context.Context) error {
	d.resets++
	d.receiver = receiver{guarded: d.guarded}
	d.grant, d.pending = 1, nil
	return nil
}

var (
	disabled  = errors.New("no pending request")
	lostReply = errors.New("write acknowledgement lost")
)

func (d *delayed) Apply(_ context.Context, event string) error {
	d.applied = append(d.applied, event)
	switch event {
	case "queue":
		grant := d.grant
		d.pending = func() { d.write(grant) }
	case "rotate":
		d.grant++
	case "barrier":
		d.minimum = d.grant
	case "deliver", "deliver-without-ack":
		if d.pending == nil {
			return disabled
		}
		d.pending()
		d.pending = nil
		if event == "deliver-without-ack" {
			return lostReply
		}
	default:
		return errors.New("unknown receiver operation")
	}
	return nil
}

func (d *delayed) Observe(context.Context) (readback, error) {
	v := readback{d.minimum, d.stored}
	d.observed = append(d.observed, v)
	return v, nil
}

func config() replay.Config {
	return replay.Config{
		Test: "TestDelayedWrite", Predicate: "stale-write", AdapterBuild: "adapter-1", TargetBuild: "receiver-1",
		Timeout: time.Second,
		Events: map[string]string{
			"Send": "queue", "Revoke": "rotate", "Fence": "barrier",
			"Arrive": "deliver", "LoseReply": "deliver-without-ack",
		},
	}
}

func reports(events ...string) (contract.ModelReport, contract.ModelReport) {
	report := func(mode string) contract.ModelReport {
		trace := &contract.Trace{
			Mode: mode, Alphabet: []string{"Send", "Revoke", "Fence", "Arrive", "LoseReply"},
			Events: append([]string{}, events...),
		}
		c := &contract.Report{
			Version: contract.Version, Tool: "go4t-test", Target: "safe", Scope: "explore", Gate: contract.Blocked,
			SubjectSHA256: contract.Fingerprint("delayed"), ContractSHA256: contract.Fingerprint("fence"), Trace: trace,
		}
		trace.SHA256 = contract.TraceDigest(c, trace.Alphabet, trace.Events)
		return contract.ModelReport{Contract: c, Report: verify.Report{
			Verdict: verify.Counterexample, Checked: uint64(len(events)) + 1, Events: slices.Clone(events),
		}}
	}
	source := report("search")
	if len(events) > 1 {
		source.Checked++ // Search discovered a state off the violating path.
	}
	return source, report("replay")
}

func encode(t *testing.T, report contract.ModelReport) []byte {
	t.Helper()
	b, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestDelayedWrite(t *testing.T) {
	s, r := reports("Send", "Revoke", "Fence", "Arrive")
	source, replayed := encode(t, s), encode(t, r)
	for _, tc := range []struct {
		build   string
		guarded bool
		stored  int
		outcome replay.Outcome
		verdict verify.Verdict
	}{
		{"receiver-1", false, 1, replay.Reproduced, ""},
		{"receiver-2", true, 0, replay.NotReproduced, verify.Tested},
	} {
		cfg := config()
		cfg.TargetBuild = tc.build
		d := &delayed{receiver: receiver{guarded: tc.guarded}}
		got, err := replay.Run(context.Background(), source, replayed, cfg, d, violation)
		if err != nil || got.Outcome != tc.outcome || got.Verdict != tc.verdict || got.Prefix != 4 {
			t.Fatalf("%s: %+v, %v", tc.build, got, err)
		}
		if got.TraceSHA256 != s.Contract.Trace.SHA256 || got.SubjectSHA256 != s.Contract.SubjectSHA256 ||
			got.ContractSHA256 != s.Contract.ContractSHA256 || got.Target != "safe" || got.Tool != s.Contract.Tool ||
			got.TargetBuild != tc.build || got.Test != cfg.Test || got.Predicate != cfg.Predicate || got.AdapterBuild != cfg.AdapterBuild {
			t.Fatalf("mixed evidence: %+v", got)
		}
		if d.resets != 1 || !slices.Equal(d.applied, []string{"queue", "rotate", "barrier", "deliver"}) ||
			!slices.Equal(d.observed, []readback{{}, {}, {}, {2, 0}, {2, tc.stored}}) {
			t.Fatalf("%s: operations %v, readbacks %v", tc.build, d.applied, d.observed)
		}
	}
}

func TestViolatingPrefix(t *testing.T) {
	for _, tc := range []struct {
		name      string
		events    []string
		violation func(readback) string
		outcome   replay.Outcome
		prefix    int
		invariant string
	}{
		{"initial", nil, func(readback) string { return "safe" }, replay.Reproduced, 0, "safe"},
		{"initial fixed", nil, violation, replay.NotReproduced, 0, ""},
		{"earlier", []string{"Send", "Revoke", "Fence", "Arrive"}, func(v readback) string {
			if v.minimum > 1 {
				return "safe"
			}
			return ""
		}, replay.Diverged, 3, "safe"},
		{"different", []string{"Revoke", "Fence"}, func(v readback) string {
			if v.minimum > 1 {
				return "other"
			}
			return ""
		}, replay.Diverged, 2, "other"},
	} {
		s, r := reports(tc.events...)
		d := new(delayed)
		got, err := replay.Run(context.Background(), encode(t, s), encode(t, r), config(), d, tc.violation)
		if err != nil || got.Outcome != tc.outcome || got.Prefix != tc.prefix || got.Violation != tc.invariant ||
			len(d.applied) != tc.prefix || len(d.observed) != tc.prefix+1 {
			t.Fatalf("%s: %+v, %v, operations %v, observations %v", tc.name, got, err, d.applied, d.observed)
		}
	}
}

func TestUnavailableStepIsNeverRetried(t *testing.T) {
	for _, tc := range []struct {
		events []string
		err    error
		prefix int
		stored int
	}{
		{[]string{"Arrive", "Send"}, disabled, 1, 0},
		{[]string{"Send", "Revoke", "Fence", "LoseReply"}, lostReply, 4, 1},
	} {
		s, r := reports(tc.events...)
		d := new(delayed)
		got, err := replay.Run(context.Background(), encode(t, s), encode(t, r), config(), d, violation)
		if !errors.Is(err, tc.err) || got.Outcome != replay.Inconclusive || got.Prefix != tc.prefix ||
			d.stored != tc.stored || len(d.applied) != tc.prefix || len(d.observed) != tc.prefix {
			t.Fatalf("%v: %+v, %v, receiver %+v", tc.events, got, err, d)
		}
	}
}

type unreadable struct{ delayed }

func (d *unreadable) Observe(ctx context.Context) (readback, error) {
	v, err := d.delayed.Observe(ctx)
	if v.stored != 0 {
		return v, errors.New("incomplete readback")
	}
	return v, err
}

func TestFailedReadbackIsNotAViolation(t *testing.T) {
	s, r := reports("Send", "Revoke", "Fence", "Arrive")
	d := new(unreadable)
	got, err := replay.Run(context.Background(), encode(t, s), encode(t, r), config(), d, violation)
	if err == nil || got.Outcome != replay.Inconclusive || got.Prefix != 4 || got.Violation != "" {
		t.Fatalf("failed readback: %+v, %v", got, err)
	}
}

type stalled struct{ delayed }

func (*stalled) Reset(ctx context.Context) error {
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("missing replay deadline")
	}
	<-ctx.Done()
	return nil // A late result must not count as a successful reset.
}

func TestCancellation(t *testing.T) {
	s, r := reports("Send")
	source, replayed := encode(t, s), encode(t, r)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := new(delayed)
	got, err := replay.Run(ctx, source, replayed, config(), d, func(readback) string {
		if d.pending != nil {
			cancel()
			return "safe"
		}
		return ""
	})
	if !errors.Is(err, context.Canceled) || got.Outcome != replay.Inconclusive || got.Prefix != 1 {
		t.Fatalf("cancellation during check: %+v, %v", got, err)
	}
	got, err = replay.Run(ctx, source, replayed, config(), d, violation)
	if !errors.Is(err, context.Canceled) || got.Outcome != replay.Inconclusive || d.resets != 1 {
		t.Fatalf("canceled before reset: %+v, %v, resets %d", got, err, d.resets)
	}
	cfg := config()
	cfg.Timeout = time.Millisecond
	blocked := new(stalled)
	got, err = replay.Run(context.Background(), source, replayed, cfg, blocked, violation)
	if !errors.Is(err, context.DeadlineExceeded) || got.Outcome != replay.Inconclusive || got.Prefix != 0 || len(blocked.observed) != 0 {
		t.Fatalf("deadline: %+v, %v, observations %v", got, err, blocked.observed)
	}
}
