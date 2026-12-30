package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/reoring/go4t/replay"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/linear"
	"github.com/reoring/go4t/verify/mutation"
	"github.com/reoring/go4t/verify/shrink"
)

// Each candidate executes on a fresh single-key ledger. The receipt is
// durable before the response is lost. Never delete a recorded write while
// keeping an old reply from the same run.
func recordCharges(t *testing.T, commands []string, forgetReceipt bool) []linear.Call[string, int64] {
	t.Helper()
	var recorder replay.Recorder[string, int64]
	var reserved, charged bool
	balance := int64(100)
	for _, cmd := range commands {
		lost := cmd == "Drop"
		client := uint64(2)
		if lost {
			cmd = "Commit"
			client = 1
		}
		id := recorder.Invoke(client, cmd)
		var reply int64
		switch cmd {
		case "Reserve":
			reserved = true
		case "Commit":
			if !reserved {
				reply = -1
			} else if !charged || forgetReceipt {
				balance -= 10
				charged = true
			}
		case "Balance":
			reply = balance
		default:
			t.Fatalf("unknown command %s", cmd)
		}
		if !lost {
			if err := recorder.Return(id, reply); err != nil {
				t.Fatal(err)
			}
		}
	}
	return recorder.History()
}

func TestLinearizeRecordedRetry(t *testing.T) {
	dir := toolsModule(t)
	base, err := filepath.Abs("../../examples/counterexamples/reservation")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(base, "reservation.gt")
	if _, diag, code := toolsCommand(t, dir, "", "check", file); code != 0 {
		t.Fatal(diag)
	}
	observed, diag, code := toolsCommand(t, dir, "", "linearize", base, "--history", filepath.Join(base, "double-charge.json"), "--shrink", "prefix")
	var example linear.Result
	if err := json.Unmarshal([]byte(observed), &example); err != nil || code != 1 || example.Outcome != linear.NonLinearizable || example.Prefix != 7 {
		t.Fatalf("recorded example: exit %d, %s %s", code, observed, diag)
	}
	type state uint8
	model := linear.Model[state, string, int64]{Apply: func(s state, op string) (state, int64) {
		switch op {
		case "Reserve":
			return max(1, s), 0
		case "Commit":
			if s == 0 {
				return s, -1
			}
			return 2, 0
		case "Balance":
			if s == 2 {
				return s, 90
			}
			return s, 100
		default:
			panic(op)
		}
	}, EqualReply: func(a, b int64) bool { return a == b }}
	ctx := context.Background()
	m := mutation.Mutation{Name: "forget-receipt", Baseline: "ledger:v1", Variant: "ledger:no-receipt", Protocol: "reservation:single-key-v1", Expected: []verify.FailureID{{Domain: "linearizability", Property: "reservation", Kind: "NO_LINEARIZATION"}}}
	observe := func(ctx context.Context, commands []string, broken bool) verify.Assessment {
		h := recordCharges(t, commands, broken)
		subject := m.Baseline
		if broken {
			subject = m.Variant
		}
		r := linear.Check(ctx, model, h, linear.Limits{Configs: 4096})
		if r.Outcome == linear.Linearizable {
			if err := linear.Replay(model, h, r.Order); err != nil {
				t.Fatal(err)
			}
		}
		return r.Assessment(subject, m.Protocol, "reservation")
	}
	original := []string{"Balance", "Reserve", "Balance", "Drop", "Commit", "Balance", "Balance"}
	probe := func(ctx context.Context, path []string) (verify.Assessment, error) {
		return observe(ctx, path, true), nil
	}
	r, err := shrink.Sequence(ctx, original, probe, 64)
	if err != nil || !r.Minimal || !slices.Equal(r.Witness, []string{"Reserve", "Drop", "Commit", "Balance"}) {
		t.Fatalf("%+v: %v", r, err)
	}
	if outcome := mutation.Evaluate(m, observe(ctx, r.Witness, false), r.Assessment); outcome != mutation.Caught {
		t.Fatal(outcome)
	}
	for _, broken := range []bool{false, true} {
		h := recordCharges(t, r.Witness, broken)
		data, err := json.Marshal(h)
		if err != nil {
			t.Fatal(err)
		}
		toolsWrite(t, filepath.Join(dir, "calls.json"), string(data))
		out, diag, code := toolsCommand(t, dir, "", "linearize", file, "--history", "calls.json", "--shrink", "prefix")
		var result linear.Result
		if err := json.Unmarshal([]byte(out), &result); err != nil || (broken && (code != 1 || result.Outcome != linear.NonLinearizable || result.Prefix != 7)) || (!broken && (code != 0 || result.Outcome != linear.Linearizable)) {
			t.Fatalf("broken=%t exit=%d: %s %s", broken, code, out, diag)
		}
		t.Logf("%t: balance=%d outcome=%s prefix=%d, fresh reduction %d -> %d (%d probes)", broken, *h[3].Output, result.Outcome, result.Prefix, len(original), len(r.Witness), r.Calls)
	}
}
