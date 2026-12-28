package replay_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/replay"
	"github.com/reoring/go4t/verify"
)

func reject(t *testing.T, source, replayed []byte, cfg replay.Config) {
	t.Helper()
	d := new(delayed)
	// Even an immediate violation must not hide a bad suffix or mapping.
	got, err := replay.Run(context.Background(), source, replayed, cfg, d, func(readback) string { return "safe" })
	if err == nil || got != (replay.Result{}) || d.resets != 0 || len(d.applied) != 0 || len(d.observed) != 0 {
		t.Fatalf("invalid input reached fixture: %+v, %v, %+v", got, err, d)
	}
}

func TestRequireExplicitInitialTrace(t *testing.T) {
	s, r := reports()
	source, replayed := encode(t, s), encode(t, r)
	for _, replacement := range []string{"", `"events":null,`, `"events":[],"events":[],`, `"Events":[],`, `"extra":0,"events":[],`} {
		mutate := func(b []byte) []byte {
			return bytes.Replace(b, []byte(`"events":[],`), []byte(replacement), 1)
		}
		reject(t, mutate(source), replayed, config())
		reject(t, source, mutate(replayed), config())
	}
	reject(t, source, append(replayed, []byte(`{}`)...), config())
	s.Checked = 2
	reject(t, encode(t, s), replayed, config())
}

func TestRejectInvalidPairBeforeReset(t *testing.T) {
	type report = contract.ModelReport
	for _, tc := range []struct {
		name   string
		change func(s, r *report)
	}{
		{"legacy", func(s, r *report) { s.Contract = nil }},
		{"missing trace", func(s, r *report) { r.Contract.Trace = nil }},
		{"search verdict", func(s, r *report) { s.Verdict = verify.Exhaustive }},
		{"replay verdict", func(s, r *report) { r.Verdict = verify.Tested }},
		{"two searches", func(s, r *report) { r.Contract.Trace.Mode = "search" }},
		{"two replays", func(s, r *report) { s.Contract.Trace.Mode = "replay" }},
		{"unsupported version", func(s, r *report) { s.Contract.Version, r.Contract.Version = 2, 2 }},
		{"wrong scope", func(s, r *report) { s.Contract.Scope, r.Contract.Scope = "native", "native" }},
		{"tool", func(s, r *report) { r.Contract.Tool = "different" }},
		{"invariant", func(s, r *report) { r.Contract.Target = "different" }},
		{"model", func(s, r *report) { r.Contract.SubjectSHA256 = contract.Fingerprint("other") }},
		{"contract", func(s, r *report) { r.Contract.ContractSHA256 = contract.Fingerprint("other") }},
		{"missing top-level path", func(s, r *report) { r.Events = nil }},
		{"altered top-level suffix", func(s, r *report) { s.Events[1] = "Fence" }},
		{"duplicate alphabet", func(s, r *report) { s.Contract.Trace.Alphabet[4] = "Send" }},
		{"reordered alphabet", func(s, r *report) {
			a := r.Contract.Trace.Alphabet
			a[0], a[1] = a[1], a[0]
		}},
		{"altered suffix", func(s, r *report) { _, *r = reports("Send", "Fence") }},
		{"unknown suffix", func(s, r *report) { *s, *r = reports("Send", "Missing") }},
		{"forged trace", func(s, r *report) {
			s.Contract.Trace.SHA256 = contract.Fingerprint("other")
			r.Contract.Trace.SHA256 = s.Contract.Trace.SHA256
		}},
		{"too few discoveries", func(s, r *report) { s.Checked = 2 }},
		{"past BFS witness", func(s, r *report) { s.Checked = 9 }},
		{"replay omitted state", func(s, r *report) { r.Checked-- }},
		{"replay copied BFS count", func(s, r *report) { r.Checked = s.Checked }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, r := reports("Send", "Revoke")
			tc.change(&s, &r)
			reject(t, encode(t, s), encode(t, r), config())
		})
	}
}

func TestIncompleteSetup(t *testing.T) {
	s, r := reports("Send")
	source, replayed := encode(t, s), encode(t, r)
	for _, change := range []func(*replay.Config){
		func(c *replay.Config) { c.Test = "" },
		func(c *replay.Config) { c.Predicate = "" },
		func(c *replay.Config) { c.AdapterBuild = "" },
		func(c *replay.Config) { c.TargetBuild = "main" },
		func(c *replay.Config) { c.Timeout = 0 },
		func(c *replay.Config) { delete(c.Events, "LoseReply") },
		func(c *replay.Config) { c.Events["LoseReply"] = "deliver" },
		func(c *replay.Config) { c.Events["Fence"] = "" },
		func(c *replay.Config) { c.Events["Extra"] = "extra" },
		func(c *replay.Config) {
			delete(c.Events, "Fence")
			c.Events["Extra"] = "barrier"
		},
	} {
		cfg := config()
		change(&cfg)
		reject(t, source, replayed, cfg)
	}
	d := new(delayed)
	if _, err := replay.Run(context.Background(), source, replayed, config(), d, nil); err == nil || d.resets != 0 {
		t.Fatalf("missing predicate: %v, resets %d", err, d.resets)
	}
	if _, err := replay.Run(context.Background(), source, replayed, config(), (*delayed)(nil), violation); err == nil {
		t.Fatal("accepted nil fixture")
	}
}
