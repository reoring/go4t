package mutation

import (
	"testing"

	"github.com/reoring/go4t/verify"
)

func TestMutationGate(t *testing.T) {
	id := verify.FailureID{Domain: "conformance", Property: "charge-once", Kind: "commit-count", Operation: "retry", Field: "B", Fault: "lost-reply"}
	other := id
	other.Fault = "timeout"
	m := Mutation{Name: "drop-receipt", Baseline: "ledger@1", Variant: "ledger@2", Protocol: "charges/plan@1", Expected: []verify.FailureID{id}}
	base := verify.Assessment{Subject: m.Baseline, Protocol: m.Protocol, Outcome: verify.Passed}
	variant := verify.Assessment{Subject: m.Variant, Protocol: m.Protocol, Outcome: verify.Failed, Failure: id}
	if got := Evaluate(m, base, variant); got != Caught {
		t.Fatalf("confirmed expected violation: %s", got)
	}

	type trial struct {
		plan          Mutation
		base, variant verify.Assessment
	}
	for _, tc := range []struct {
		name   string
		want   Outcome
		change func(*trial)
	}{
		{"second alternative", Caught, func(x *trial) { x.plan.Expected = []verify.FailureID{other, id} }},
		{"invalid alternative after match", InvalidMutant, func(x *trial) { x.plan.Expected = []verify.FailureID{id, {}} }},
		{"missing expectations", InvalidMutant, func(x *trial) { x.plan.Expected = nil }},
		{"blank name", InvalidMutant, func(x *trial) { x.plan.Name = " " }},
		{"blank baseline", InvalidMutant, func(x *trial) { x.plan.Baseline, x.base.Subject = "", "" }},
		{"blank variant", InvalidMutant, func(x *trial) { x.plan.Variant, x.variant.Subject = "", "" }},
		{"blank protocol", InvalidMutant, func(x *trial) { x.plan.Protocol, x.base.Protocol, x.variant.Protocol = "", "", "" }},
		{"same build", InvalidMutant, func(x *trial) { x.plan.Variant, x.variant.Subject = m.Baseline, m.Baseline }},
		{"swapped builds", InvalidMutant, func(x *trial) { x.base.Subject, x.variant.Subject = m.Variant, m.Baseline }},
		{"changed baseline", InvalidMutant, func(x *trial) { x.base.Subject = "ledger@3" }},
		{"changed variant", InvalidMutant, func(x *trial) { x.variant.Subject = "ledger@3" }},
		{"changed baseline protocol", InvalidMutant, func(x *trial) { x.base.Protocol = "charges/plan@2" }},
		{"changed variant protocol", InvalidMutant, func(x *trial) { x.variant.Protocol = "charges/plan@2" }},
		{"both protocols changed", InvalidMutant, func(x *trial) { x.base.Protocol, x.variant.Protocol = "other", "other" }},
		{"failed baseline", BaselineFailed, func(x *trial) { x.base.Outcome, x.base.Failure = verify.Failed, id }},
		{"invalid baseline", BaselineFailed, func(x *trial) { x.base.Outcome = verify.Invalid }},
		{"inconclusive baseline", BaselineFailed, func(x *trial) { x.base.Outcome = verify.Inconclusive }},
		{"missing baseline result", BaselineFailed, func(x *trial) { x.base.Outcome = "" }},
		{"pass with stale baseline ID", BaselineFailed, func(x *trial) { x.base.Failure = id }},
		{"matched", Survived, func(x *trial) { x.variant.Outcome, x.variant.Failure = verify.Passed, verify.FailureID{} }},
		{"invalid variant", InvalidMutant, func(x *trial) { x.variant.Outcome = verify.Invalid }},
		{"pass with stale ID", Inconclusive, func(x *trial) { x.variant.Outcome = verify.Passed }},
		{"stopped with stale ID", Inconclusive, func(x *trial) { x.variant.Outcome = verify.Inconclusive }},
		{"no result", Inconclusive, func(x *trial) { x.variant.Outcome = "" }},
		{"missing ID", Inconclusive, func(x *trial) { x.variant.Failure = verify.FailureID{} }},
		{"blank domain", Inconclusive, func(x *trial) { x.variant.Failure.Domain = " " }},
		{"blank property", Inconclusive, func(x *trial) { x.variant.Failure.Property = " " }},
		{"blank kind", Inconclusive, func(x *trial) { x.variant.Failure.Kind = " " }},
		{"wrong domain", WrongFailure, func(x *trial) { x.variant.Failure.Domain = "progress" }},
		{"wrong property", WrongFailure, func(x *trial) { x.variant.Failure.Property = "refund-once" }},
		{"wrong kind", WrongFailure, func(x *trial) { x.variant.Failure.Kind = "wrong-target" }},
		{"wrong operation", WrongFailure, func(x *trial) { x.variant.Failure.Operation = "send" }},
		{"wrong field", WrongFailure, func(x *trial) { x.variant.Failure.Field = "A" }},
		{"wrong fault", WrongFailure, func(x *trial) { x.variant.Failure = other }},
	} {
		x := trial{m, base, variant}
		tc.change(&x)
		if got := Evaluate(x.plan, x.base, x.variant); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}
