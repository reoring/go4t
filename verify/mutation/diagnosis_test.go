package mutation

import (
	"testing"

	"github.com/reoring/go4t/verify"
)

type counts struct{ free, used int }

func TestDiagnoseStages(t *testing.T) {
	for _, tc := range []struct {
		event, property string
		reserve         int
		reset           bool
		want            Diagnosis
	}{
		{"Swap", "total", 0, false, NotReached},
		{"Retry", "total", 1, false, NotInfected},
		{"Retry", "total", 0, true, Masked},
		{"Retry", "free", 0, false, NotObserved},
		{"Retry", "nonNegative", 0, false, MissingProperty},
		{"Retry", "total", 0, false, Detected},
	} {
		t.Run(string(tc.want), func(t *testing.T) {
			failure := verify.FailureID{Domain: "safety", Property: tc.property, Kind: "violation"}
			m := Mutation{Name: "reset-used", Baseline: "original", Variant: "reset", Protocol: t.Name(), Expected: []verify.FailureID{failure}}
			observe := func(s counts) counts {
				if tc.property == "free" {
					s.used = 0
				}
				return s
			}
			run := func(subject string) Trace[counts, counts, counts] {
				local := counts{7 - tc.reserve, tc.reserve}
				if tc.event == "Swap" {
					local.free, local.used = local.used, local.free
				} else if subject == m.Variant {
					local.used = 1
				}
				final := local
				if tc.reset {
					final = counts{7, 0}
				}
				read := observe(final)
				a := verify.Assessment{Subject: subject, Protocol: m.Protocol, Outcome: verify.Passed}
				if read.free < 0 || read.used < 0 || tc.property == "total" && read.free+read.used != 7 {
					a.Outcome, a.Failure = verify.Failed, failure
				}
				return Trace[counts, counts, counts]{Assessment: a, Events: []string{tc.event}, Branch: tc.event, Local: &local, Final: &final, Read: &read}
			}
			if got := Diagnose(m, "Retry", run(m.Baseline), run(m.Variant), observe); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestDiagnoseRejectsUnrelatedEvidence(t *testing.T) {
	type trace = Trace[int, int, int]
	id := verify.FailureID{Domain: "safety", Property: "total", Kind: "violation"}
	m := Mutation{Name: "edit", Baseline: "a", Variant: "b", Protocol: "v1", Expected: []verify.FailureID{id}}
	zero, one := 0, 1
	for _, tc := range []struct {
		name   string
		change func(a, b *trace)
	}{
		{"rejected setup", func(a, b *trace) { a.Assessment.Outcome = verify.Invalid }},
		{"incomplete", func(a, b *trace) { b.Assessment.Outcome = verify.Inconclusive }},
		{"different builds", func(a, b *trace) { b.Assessment.Subject = m.Baseline }},
		{"different input", func(a, b *trace) { b.Events[0] = "Other" }},
		{"different occurrence", func(a, b *trace) { b.At = 0 }},
		{"different oracle", func(a, b *trace) { b.Assessment.Protocol = "v2" }},
		{"both scopes drifted", func(a, b *trace) { a.Assessment.Protocol, b.Assessment.Protocol = "v2", "v2" }},
		{"missing branch", func(a, b *trace) { b.Branch = "" }},
		{"missing local", func(a, b *trace) { a.Local = nil }},
		{"missing final", func(a, b *trace) { b.Final = nil }},
		{"missing read", func(a, b *trace) { a.Read = nil }},
		{"stale read", func(a, b *trace) { b.Read = a.Read }},
		{"drift before site", func(a, b *trace) { a.Branch, b.Branch = "Swap", "Swap" }},
		{"divergence after equal local", func(a, b *trace) { b.Local = a.Local }},
		{"wrong failure", func(a, b *trace) { b.Assessment.Failure.Property = "other" }},
		{"failure on identical read", func(a, b *trace) { b.Final, b.Read = a.Final, a.Read }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := trace{Assessment: verify.Assessment{Subject: m.Baseline, Protocol: m.Protocol, Outcome: verify.Passed}, Events: []string{"Setup", "Retry"}, At: 1, Branch: "Retry", Local: &zero, Final: &zero, Read: &zero}
			b := trace{Assessment: verify.Assessment{Subject: m.Variant, Protocol: m.Protocol, Outcome: verify.Failed, Failure: id}, Events: []string{"Setup", "Retry"}, At: 1, Branch: "Retry", Local: &one, Final: &one, Read: &one}
			tc.change(&a, &b)
			if got := Diagnose(m, "Retry", a, b, func(i int) int { return i }); got != Unknown {
				t.Fatalf("accepted invalid pair: %s", got)
			}
		})
	}
}
