package verification

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

func progressEvidenceFixture() (ProgressRequest, progressPlan) {
	req := ProgressRequest{
		Name: "delivery", Mode: "declared", Tool: "test-build", SourceDigest: contract.Fingerprint("original"),
		Options: temporal.Options{
			Depth: -1, States: 100, Edges: 200, Timeout: time.Second,
			Fairness:   temporal.Fairness{Weak: []string{"Send"}, Strong: []string{"Ack"}},
			Candidates: []string{"Tick", "Ack"},
		},
	}
	plan := progressPlan{Name: req.Name, Events: []string{"Tick", "Send", "Ack"}, Declared: req.Options.Fairness, Candidates: req.Options.Candidates}
	return req, plan
}

func progressEvidenceSearch(t *testing.T, req ProgressRequest, plan progressPlan) ProgressReport {
	t.Helper()
	r, path, err := progressEvidence(context.Background(), ".", req, plan)
	if err != nil || path != nil {
		t.Fatalf("search: path=%+v err=%v", path, err)
	}
	return r
}

func progressEvidenceJSON(t *testing.T, r ProgressReport) []byte {
	t.Helper()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestProgressEvidenceReplayIntegrity(t *testing.T) {
	req, plan := progressEvidenceFixture()
	r := progressEvidenceSearch(t, req, plan)
	r.Verdict, r.Checked, r.Transitions = verify.Counterexample, 2, 2
	r.Witness = &temporal.Witness{Kind: "LIVELOCK", Lasso: temporal.Lasso{Prefix: []string{}, Loop: []string{"Tick", "Ack"}}}
	finishProgress(req, &r)
	source := progressEvidenceJSON(t, r)
	req.Replay, req.SourceDigest = source, contract.Fingerprint("corrected")
	current, path, err := progressEvidence(context.Background(), ".", req, plan)
	if err != nil || path == nil || path.Prefix == nil || len(path.Prefix) != 0 || path.PendingFrom != 0 || !slices.Equal(path.Loop, r.Witness.Loop) ||
		current.Subject == r.Subject || current.Witness != nil || current.Contract != nil {
		t.Fatalf("corrected model replay: %+v path=%+v err=%v", current, path, err)
	}
	for _, field := range []string{`"prefix":[],`, `"pending_from":0,`, `"transitions":2,`} {
		if _, err := readProgressLasso(bytes.Replace(source, []byte(field), nil, 1), &current); err == nil {
			t.Errorf("accepted missing %s", field)
		}
	}
	for _, tc := range []struct {
		name   string
		change func(*ProgressReport)
	}{
		{"property", func(x *ProgressReport) { x.Property = "cleanup" }},
		{"mode", func(x *ProgressReport) { x.Mode = "none" }},
		{"strengths", func(x *ProgressReport) { x.Fairness.Weak, x.Fairness.Strong = x.Fairness.Strong, x.Fairness.Weak }},
		{"alphabet", func(x *ProgressReport) { x.Alphabet = []string{"Send", "Tick", "Ack"} }},
		{"candidates", func(x *ProgressReport) { x.Candidates = []string{"Ack"} }},
	} {
		other := r
		tc.change(&other)
		if _, err := readProgressLasso(source, &other); err == nil {
			t.Errorf("replayed under a different %s", tc.name)
		}
		// Changing both the selected question and the saved metadata must
		// still fail: the digest must bind that part of the question.
		if _, err := readProgressLasso(progressEvidenceJSON(t, other), &other); err == nil {
			t.Errorf("digest did not cover %s", tc.name)
		}
	}
	bad := r
	bad.Verdict = verify.Tested
	if _, err := readProgressLasso(progressEvidenceJSON(t, bad), &current); err == nil {
		t.Error("accepted a non-counterexample as a replay source")
	}
	bad.Verdict, bad.Subject = r.Verdict, current.Subject
	if _, err := readProgressLasso(progressEvidenceJSON(t, bad), &current); err == nil {
		t.Error("replaced original subject")
	}
	r.Witness.Loop = []string{"Tick", "Send"}
	if _, err := readProgressLasso(progressEvidenceJSON(t, r), &current); err == nil {
		t.Error("replaced a loop event with another alphabet member")
	}
	// The flattened event sequence is unchanged, but the loop entry moved.
	r.Witness.Prefix, r.Witness.Loop = []string{"Tick"}, []string{"Ack"}
	if _, err := readProgressLasso(progressEvidenceJSON(t, r), &current); err == nil {
		t.Error("moved loop boundary")
	}
	finishProgress(req, &r)
	r.Witness.PendingFrom = 1
	if _, err := readProgressLasso(progressEvidenceJSON(t, r), &current); err == nil {
		t.Error("moved trigger to another valid prefix index")
	}
}

func TestProgressEvidenceRejectsMalformedPathsEvenWithDigest(t *testing.T) {
	req, plan := progressEvidenceFixture()
	r := progressEvidenceSearch(t, req, plan)
	r.Verdict = verify.Counterexample
	for _, tc := range []struct {
		prefix, loop []string
		kind         string
		valid        bool
	}{
		{[]string{}, []string{temporal.Terminal, temporal.Terminal}, "DEADLOCK", true},
		{[]string{temporal.Terminal}, []string{temporal.Terminal}, "DEADLOCK", false},
		{[]string{}, []string{temporal.Terminal, "Ack"}, "DEADLOCK", false},
		{[]string{}, []string{"Tick", temporal.Terminal}, "LIVELOCK", false},
		{[]string{}, []string{"Tick", "Other"}, "LIVELOCK", false},
		{[]string{}, []string{}, "LIVELOCK", false},
	} {
		r.Witness = &temporal.Witness{Kind: tc.kind, Lasso: temporal.Lasso{Prefix: tc.prefix, Loop: tc.loop}}
		finishProgress(req, &r)
		if _, err := readProgressLasso(progressEvidenceJSON(t, r), &r); (err == nil) != tc.valid {
			t.Errorf("prefix=%v loop=%v: %v", tc.prefix, tc.loop, err)
		}
	}
}

func progressEvidenceContract(target string) *contract.Input {
	pins := &contract.Pins{Test: "TestDelivery", Build: "provider-1", Scope: "isolated"}
	return &contract.Input{
		Spec: contract.Spec{Version: contract.Version, Target: target, Assumptions: []contract.Assumption{
			{ID: "sender", Statement: "Sender scheduled", Event: "Send", Evidence: pins},
			{ID: "receiver", Statement: "Receiver scheduled", Event: "Ack", Evidence: pins},
		}},
		Digest: contract.Fingerprint("delivery contract"),
	}
}

func TestProgressEvidenceContractReplay(t *testing.T) {
	req, plan := progressEvidenceFixture()
	req.Contract = progressEvidenceContract(req.Name)
	r := progressEvidenceSearch(t, req, plan)
	r.Verdict = verify.Counterexample
	r.Witness = &temporal.Witness{Kind: "LIVELOCK", Lasso: temporal.Lasso{Prefix: []string{"Send"}, Loop: []string{"Tick"}, PendingFrom: 1}}
	finishProgress(req, &r)
	req.Replay, req.Options.Suggest = progressEvidenceJSON(t, r), true
	current, path, err := progressEvidence(context.Background(), ".", req, plan)
	if err != nil || path == nil || path.PendingFrom != 1 || r.Contract.Trace != nil || current.Subject != r.Subject {
		t.Fatalf("contract replay: %+v path=%+v err=%v", current, path, err)
	}
	req.Options.Edges++
	if _, _, err := progressEvidence(context.Background(), ".", req, plan); err == nil || !strings.Contains(err.Error(), "subject") {
		t.Errorf("changed limits: %v", err)
	}
	current.Contract.ContractSHA256 = contract.Fingerprint("new contract")
	if _, err := readProgressLasso(req.Replay, &current); err == nil {
		t.Error("accepted changed contract")
	}
	current.Contract = nil
	if _, err := readProgressLasso(req.Replay, &current); err == nil {
		t.Error("downgraded contracted replay")
	}
	r.Contract = nil
	if _, err := readProgressLasso(progressEvidenceJSON(t, r), &current); err == nil {
		t.Error("stripped contract without invalidating witness")
	}
}

func TestProgressEvidenceFairnessGate(t *testing.T) {
	req, plan := progressEvidenceFixture()
	in := progressEvidenceContract(req.Name)
	req.Contract = in
	check := func(gate, status string) ProgressReport {
		t.Helper()
		r := progressEvidenceSearch(t, req, plan)
		r.Verdict = verify.Exhaustive
		finishProgress(req, &r)
		c := r.Contract
		if r.Verdict != verify.Exhaustive || c.Gate != gate || len(c.Dependencies) != 2 || c.Dependencies[0].Status != status || c.Dependencies[1].Status != status {
			t.Fatalf("want %s/%s, got %s %+v", gate, status, r.Verdict, c)
		}
		return r
	}
	open := check(contract.Blocked, "OPEN")
	for _, a := range in.Assumptions {
		in.Receipts = append(in.Receipts, contract.Receipt{
			Version: contract.Version, Pins: *a.Evidence, SubjectSHA256: open.Subject,
			ContractSHA256: in.Digest, Assumption: a.ID, Outcome: "SUPPORTED",
		})
	}
	req.Options.Suggest = true
	check(contract.Ready, "SUPPORTED")
	req.Options.States++
	check(contract.Blocked, "STALE")
	req.Options.States--

	// A generic claim and a claim about a candidate cannot cover either
	// applied action, even with matching observations for both claims.
	in.Assumptions[0].Event, in.Assumptions[1].Event = "", "Tick"
	in.Digest = contract.Fingerprint("other selectors")
	for i := range in.Receipts {
		in.Receipts[i].ContractSHA256 = in.Digest
	}
	missing := check(contract.Blocked, "SUPPORTED")
	reasons := strings.Join(missing.Contract.Reasons, " ")
	if !strings.Contains(reasons, "Send") || !strings.Contains(reasons, "Ack") {
		t.Fatalf("missing fairness requirements: %s", reasons)
	}
	in.Assumptions[0].Event = "Other"
	if _, _, err := progressEvidence(context.Background(), ".", req, plan); err == nil || !strings.Contains(err.Error(), "unknown event") {
		t.Fatalf("unknown selector: %v", err)
	}
}
