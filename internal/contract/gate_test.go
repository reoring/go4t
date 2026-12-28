package contract

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/verify"
)

func gateReport(in *Input, scope string) Report {
	return Report{
		Version: Version, Target: in.Target, Tool: "v1", Scope: scope,
		SubjectSHA256: Fingerprint("model"), ContractSHA256: in.Digest,
	}
}

func TestGateMatchesObservationIdentity(t *testing.T) {
	spec, file, support := observationFixture(t)
	in, err := Load(spec, []string{file}, "safe", "explore")
	if err != nil {
		t.Fatal(err)
	}
	r := gateReport(in, "explore")
	for _, vary := range []func(*Receipt){
		func(o *Receipt) { o.Test = "OtherTest" }, func(o *Receipt) { o.Build = "receiver-1" },
		func(o *Receipt) { o.Scope = "different" }, func(o *Receipt) { o.SubjectSHA256 = Fingerprint("other") },
		func(o *Receipt) { o.ContractSHA256 = Fingerprint("previous") },
	} {
		stale := support
		stale.Outcome = "REFUTED"
		vary(&stale)
		in.Receipts = []Receipt{stale}
		Evaluate(in, &r, verify.Exhaustive)
		if r.Gate != Blocked || r.Dependencies[0].Status != "STALE" || len(r.Dependencies[0].Receipts) != 0 {
			t.Fatalf("obsolete evidence counted as current: %+v", r)
		}
		for _, receipts := range [][]Receipt{{stale, support}, {support, stale}} {
			in.Receipts = receipts
			Evaluate(in, &r, verify.Exhaustive)
			d := r.Dependencies[0]
			if r.Gate != Ready || len(r.Reasons) != 0 || d.Status != "SUPPORTED" ||
				!slices.Equal(d.Receipts, []Receipt{support}) || !slices.Equal(d.Stale, []Receipt{stale}) {
				t.Fatalf("stale refutation overrode current evidence: %+v", r)
			}
		}
	}
	writeGateFile(t, spec, observationSpec+"\n")
	in, err = Load(spec, []string{file}, "safe", "explore")
	if err != nil {
		t.Fatal(err)
	}
	r = gateReport(in, "explore")
	Evaluate(in, &r, verify.Proved)
	if r.Gate != Blocked || r.Dependencies[0].Status != "STALE" {
		t.Fatalf("reused evidence after contract bytes changed: %+v", r)
	}
}

func TestGateRefutationAndOpenClaimsSurviveFailure(t *testing.T) {
	spec, file, support := observationFixture(t)
	mixed := strings.Replace(observationSpec, `"assumptions":[`, `"assumptions":[{"id":"free","statement":"External."},`, 1)
	writeGateFile(t, spec, mixed)
	support.ContractSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(mixed)))
	unbound, refutation := support, support
	unbound.Assumption = "free"
	refutation.Outcome = "REFUTED"
	freeFile, refutedFile := file+".free", file+".refuted"
	writeObservation(t, freeFile, unbound)
	writeObservation(t, file, support)
	writeObservation(t, refutedFile, refutation)
	for _, files := range [][]string{{file, freeFile, refutedFile}, {refutedFile, freeFile, file}} {
		in, err := Load(spec, files, "safe", "explore")
		if err != nil {
			t.Fatal(err)
		}
		r := gateReport(in, "explore")
		trace := &Trace{Mode: "search", Alphabet: []string{"Arrive"}, Events: []string{}}
		trace.SHA256 = TraceDigest(&r, trace.Alphabet, trace.Events)
		r.Trace = trace
		Evaluate(in, &r, verify.Counterexample)
		if r.Gate != Blocked || r.Trace != trace || r.Dependencies[0].Status != "OPEN" ||
			r.Dependencies[1].Status != "REFUTED" || len(r.Dependencies[1].Receipts) != 2 || len(r.Reasons) != 3 {
			t.Fatalf("lost independent failures: %+v", r)
		}
		before := r
		Evaluate(in, &r, verify.Counterexample)
		if !reflect.DeepEqual(before, r) {
			t.Fatalf("repeated evaluation changed result: %+v -> %+v", before, r)
		}
		r.Trace = nil
		Evaluate(in, &r, verify.Exhaustive)
		if r.Gate != Blocked || r.Dependencies[1].Status != "REFUTED" || len(r.Reasons) != 2 {
			t.Fatalf("model success hid refutation: %+v", r)
		}
	}
}

func TestGateRequiresIdentityAndProof(t *testing.T) {
	spec, file, _ := observationFixture(t)
	in, err := Load(spec, []string{file}, "safe", "explore")
	if err != nil {
		t.Fatal(err)
	}
	for _, breakIdentity := range []func(*Report){
		func(r *Report) { r.Version++ }, func(r *Report) { r.Target = "other" },
		func(r *Report) { r.Tool = " " }, func(r *Report) { r.Scope = "other" },
		func(r *Report) { r.Scope = "native" }, func(r *Report) { r.SubjectSHA256 = "" },
		func(r *Report) { r.ContractSHA256 = Fingerprint("wrong") },
	} {
		r := gateReport(in, "explore")
		breakIdentity(&r)
		Evaluate(in, &r, verify.Exhaustive)
		if r.Gate != Blocked || len(r.Reasons) == 0 {
			t.Fatalf("accepted invalid identity: %+v", r)
		}
	}
	r := gateReport(in, "explore")
	for _, v := range []verify.Verdict{"", verify.Bounded, verify.Tested, verify.Unknown, verify.Unsupported, verify.Counterexample} {
		Evaluate(in, &r, v)
		if r.Gate != Blocked || len(r.Reasons) == 0 || r.Dependencies[0].Status != "SUPPORTED" {
			t.Fatalf("verdict %q: %+v", v, r)
		}
	}
	Evaluate(in, &r, verify.Proved)
	if r.Gate != Ready || len(r.Reasons) != 0 {
		t.Fatalf("valid proof and support blocked: %+v", r)
	}
	in.Receipts = nil
	Evaluate(in, &r, verify.Exhaustive)
	if r.Gate != Blocked || r.Dependencies[0].Status != "OPEN" || len(r.Dependencies[0].Receipts) != 0 {
		t.Fatalf("reused removed receipt: %+v", r)
	}
}

func TestGateRequiresCompleteProjections(t *testing.T) {
	file := filepath.Join(t.TempDir(), "native.json")
	writeGateFile(t, file, projectionSpec)
	in, err := Load(file, nil, "decide", "native")
	if err != nil {
		t.Fatal(err)
	}
	proof := verify.Report{Verdict: verify.Exhaustive, Checked: 2}
	first := ProjectionResult{ID: "flag", Stage: "first", Report: proof, True: 1, False: 1}
	last := ProjectionResult{ID: "same", Stage: "decide", Report: proof, False: 2}
	r := gateReport(in, "native")
	for _, results := range [][]ProjectionResult{nil, {first}, {first, first}, {first, last, last}} {
		r.Projection = results
		Evaluate(in, &r, verify.Exhaustive)
		if r.Gate != Blocked || len(r.Reasons) == 0 {
			t.Fatalf("unexpected result set accepted: %+v", r)
		}
	}
	for _, change := range []func(*ProjectionResult){
		func(p *ProjectionResult) { p.Stage = "wrong" }, func(p *ProjectionResult) { p.Verdict = verify.Counterexample },
		func(p *ProjectionResult) { p.Verdict = verify.Bounded }, func(p *ProjectionResult) { p.False-- },
		func(p *ProjectionResult) { p.Checked, p.False = 0, 0 }, func(p *ProjectionResult) { p.Checked, p.False = 1, 1 },
		func(p *ProjectionResult) { p.True, p.False = ^uint64(0), 3 },
	} {
		bad := last
		change(&bad)
		r.Projection = []ProjectionResult{first, bad}
		Evaluate(in, &r, verify.Exhaustive)
		if r.Gate != Blocked || len(r.Reasons) == 0 || !reflect.DeepEqual(r.Projection[1], bad) {
			t.Fatalf("bad projection accepted or changed: %+v", r)
		}
	}
	r.Projection = []ProjectionResult{first, last}
	Evaluate(in, &r, verify.Exhaustive)
	if r.Gate != Ready || len(r.Reasons) != 0 {
		t.Fatalf("complete projection blocked: %+v", r)
	}
}
