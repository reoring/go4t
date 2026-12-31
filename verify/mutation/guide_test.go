package mutation

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/verify"
)

type seatEvent string

func (e seatEvent) String() string { return string(e) }

func pairedSeats() (Paired[counts, seatEvent], ProbeRequest, verify.Limits) {
	m := Paired[counts, seatEvent]{
		Initial:  func() (counts, counts) { return counts{1, 0}, counts{1, 0} },
		Alphabet: []seatEvent{"Move", "Retry"}, Site: "Retry",
		Step: func(a, b counts, e seatEvent) (counts, counts) {
			if e == "Move" {
				return counts{a.used, a.free}, counts{b.used, b.free}
			}
			b.used = 1
			return a, b
		},
		Read:  func(s counts) counts { return counts{free: s.free} },
		Check: func(a, b counts) (bool, bool) { return a.free >= 0, b.free >= 0 },
	}
	id := verify.FailureID{Domain: "safety", Property: "freeOnly", Kind: "violation"}
	trial := Mutation{Name: "reset", Baseline: "a", Variant: "b", Protocol: "seats", Expected: []verify.FailureID{id}}
	return m, ProbeRequest{Trial: trial, Guide: true}, verify.Limits{States: 8, Depth: -1, Timeout: time.Second}
}

func TestGuideExposesHiddenDifference(t *testing.T) {
	m, in, limits := pairedSeats()
	in.Guide = false
	first := m.Analyze(in, limits)
	if first.Status != NotObserved || !slices.Equal(first.Events, []string{"Retry"}) || first.Probes != nil {
		t.Fatalf("ordinary diagnosis: %+v", first)
	}
	in.Guide = true
	d := m.Analyze(in, limits)
	if d.Status != MissingProperty || d.At != 0 || !slices.Equal(d.Events, []string{"Retry", "Move"}) ||
		len(d.Probes) != 3 || d.Probes[0].Status != NotReached || d.Probes[1].Status != first.Status ||
		!slices.Equal(d.Probes[1].Events, first.Events) || d.Probes[2].Status != d.Status {
		t.Fatalf("lost the hidden infection or failed to propagate it: %+v", d)
	}
}

func TestGuideDelayedHiddenInfection(t *testing.T) {
	m, in, limits := pairedSeats()
	step := m.Step
	m.Step = func(a, b counts, e seatEvent) (counts, counts) {
		if e == "Retry" {
			b.used = 0 // no effect until after Move
			return a, b
		}
		return step(a, b, e)
	}
	d := m.Analyze(in, limits)
	if d.Status != MissingProperty || d.At != 1 || !slices.Equal(d.Events, []string{"Move", "Retry", "Move"}) ||
		len(d.Probes) != 4 || d.Probes[1].Status != NotInfected || !slices.Equal(d.Probes[1].Events, []string{"Retry"}) ||
		d.Probes[2].Status != NotObserved || d.Probes[2].At != 1 || !slices.Equal(d.Probes[2].Events, []string{"Move", "Retry"}) {
		t.Fatalf("failed to distinguish the common prefix, hidden split and observation: %+v", d)
	}
}

func TestGuideTriesAnotherActivationAfterMasking(t *testing.T) {
	m, in, limits := pairedSeats()
	m.Step = func(a, b counts, e seatEvent) (counts, counts) {
		if e == "Move" {
			return counts{}, counts{} // masks the first infection
		}
		if b.free == 1 {
			b.used = 1
		} else {
			b.free = 2
		}
		return a, b
	}
	d := m.Analyze(in, limits)
	if d.Status != MissingProperty || d.At != 1 || !slices.Equal(d.Events, []string{"Move", "Retry"}) ||
		len(d.Probes) != 3 || d.Probes[1].Status != NotObserved || !slices.Equal(d.Probes[1].Events, []string{"Retry"}) {
		t.Fatalf("combined unrelated activations or stopped at the first mask: %+v", d)
	}
}

func TestGuideClosedSearchAndRepeatedEdit(t *testing.T) {
	m, in, limits := pairedSeats()
	steps := 0
	m.Step = func(a, b counts, _ seatEvent) (counts, counts) {
		steps++
		return a, b
	}
	d := m.Analyze(in, limits)
	// Two self-loops in the single closed search, plus both one-step replays.
	if d.Status != NotInfected || d.Checked != 1 || steps != 4 || !slices.Equal(d.Events, []string{"Retry"}) {
		t.Fatalf("did not reuse the closed search: %+v (%d steps)", d, steps)
	}
	m.Step = func(a, b counts, e seatEvent) (counts, counts) {
		if e == "Retry" {
			b.free, b.used = 1-b.used, 1
		}
		return a, b
	}
	d = m.Analyze(in, limits)
	if d.Status != NotObserved || !slices.Equal(d.Events, []string{"Retry"}) {
		t.Fatalf("credited a second execution of the edit to the first: %+v", d)
	}
}

func TestGuideRejectsIncompleteEvidence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Paired[counts, seatEvent], *ProbeRequest, *verify.Limits)
	}{
		{"state bound", func(_ *Paired[counts, seatEvent], _ *ProbeRequest, l *verify.Limits) { l.States = 3 }},
		{"depth bound", func(_ *Paired[counts, seatEvent], _ *ProbeRequest, l *verify.Limits) { l.Depth = 1 }},
		{"same build", func(_ *Paired[counts, seatEvent], in *ProbeRequest, _ *verify.Limits) {
			in.Trial.Variant = in.Trial.Baseline
		}},
		{"missing protocol", func(_ *Paired[counts, seatEvent], in *ProbeRequest, _ *verify.Limits) { in.Trial.Protocol = "" }},
		{"ambiguous event", func(m *Paired[counts, seatEvent], _ *ProbeRequest, _ *verify.Limits) { m.Alphabet[0] = m.Site }},
		{"partial failure", func(_ *Paired[counts, seatEvent], in *ProbeRequest, _ *verify.Limits) { in.Failure.Kind = "violation" }},
		{"inconsistent read", func(m *Paired[counts, seatEvent], _ *ProbeRequest, _ *verify.Limits) {
			m.Check = func(a, b counts) (bool, bool) { return a.used == 0, b.used == 0 }
		}},
		{"oversized evidence", func(m *Paired[counts, seatEvent], _ *ProbeRequest, _ *verify.Limits) {
			m.ChangedFields = func(a, b counts) []string { return []string{strings.Repeat("f", maxProbeBytes)} }
		}},
		{"different split on replay", func(m *Paired[counts, seatEvent], _ *ProbeRequest, _ *verify.Limits) {
			step := m.Step
			resets := 0
			m.Initial = func() (counts, counts) { resets++; return counts{1, 0}, counts{1, 0} }
			m.Step = func(a, b counts, e seatEvent) (counts, counts) {
				a, b = step(a, b, e)
				if resets > 1 && e == "Retry" {
					b.used = 2 // same diagnosis, different state
				}
				return a, b
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, in, limits := pairedSeats()
			tc.change(&m, &in, &limits)
			if d := m.Analyze(in, limits); d.Status != Unknown || d.Reason == "" || len(d.Events) != 0 || len(d.Probes) != 0 {
				t.Fatalf("invented evidence: %+v", d)
			}
		})
	}
}

func TestGuideReplaysOnlyExpectedDetection(t *testing.T) {
	m, in, limits := pairedSeats()
	m.Read = func(s counts) counts { return s }
	m.Check = func(a, b counts) (bool, bool) { return a.free+a.used == 1, b.free+b.used == 1 }
	in.Trial.Expected[0].Property = "conserve"
	in.Failure, in.Events = in.Trial.Expected[0], []string{"Retry"}
	d := m.Analyze(in, limits)
	if d.Status != Detected || d.Checked != 0 || len(d.Probes) != 1 || !slices.Equal(d.Events, in.Events) {
		t.Fatalf("did not replay detection: %+v", d)
	}
	in.Events = []string{"Move", "Retry"} // after Move the reset is a no-op
	if d := m.Analyze(in, limits); d.Status != Unknown {
		t.Fatalf("substituted a more convenient witness: %+v", d)
	}
	in.Events, in.Failure.Property = []string{"Retry"}, "different"
	if d := m.Analyze(in, limits); d.Status != Unknown {
		t.Fatalf("accepted another failure: %+v", d)
	}
}
