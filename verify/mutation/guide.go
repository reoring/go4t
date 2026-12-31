package mutation

import (
	"fmt"
	"strings"
	"time"

	"github.com/reoring/go4t/verify"
)

// Paired models a single changed, unguarded arm of a total event dispatch.
// The caller pins both builds and the same pure oracle in Trial. Read keeps
// exactly the fields inspected by that oracle; ChangedFields, if provided,
// names differences in the final states, not differences in external effects.
type Paired[S comparable, E interface {
	comparable
	fmt.Stringer
}] struct {
	Initial       func() (S, S)
	Alphabet      []E
	Site          E
	Step          func(S, S, E) (S, S)
	Read          func(S) S
	Check         func(S, S) (bool, bool)
	ChangedFields func(S, S) []string
}

// ProbeRequest follows a completed comparison. Events and Failure must be
// absent for a survivor or name the exact expected counterexample together.
type ProbeRequest struct {
	Trial   Mutation
	Events  []string `json:",omitempty"`
	Failure verify.FailureID
	Guide   bool
}

// Probe is one independent replay. At indexes the actual Branch, which may
// differ from the target on a control path. No stage is shared across probes.
type Probe struct {
	Status        Diagnosis `json:"status"`
	Events        []string  `json:"events"`
	At            int       `json:"at"`
	Branch        string    `json:"branch"`
	ChangedFields []string  `json:"changed_fields,omitempty"`
}

// Analysis selects one replayed path. Checked counts paired search states,
// not probes, proofs or additional detections in the mutation matrix.
type Analysis struct {
	Status  Diagnosis `json:"status"`
	Reason  string    `json:"reason,omitempty"`
	Events  []string  `json:"events,omitempty"`
	At      int       `json:"at,omitempty"`
	Probes  []Probe   `json:"probes,omitempty"`
	Checked uint64    `json:"checked,omitempty"`
}

type pair[S comparable] struct{ a, b S }

type target[S comparable] struct {
	events []string
	want   Diagnosis
	final  pair[S]
}

// Bound the aggregate event, branch and field names retained for guidance.
// Charge delimiters as well: very long paths of short names are not free.
const maxProbeBytes = 1 << 20

func chargeNames(remaining int, names []string) int {
	for _, name := range names {
		if len(name) > remaining-3 {
			return -1
		}
		remaining -= len(name) + 3
	}
	return remaining
}

// Analyze replays a detection as-is. On survivors Guide keeps searching
// after a hidden infection, but never repeats a closed search or treats a
// missed observation as equivalence. The result is advice, not a new gate.
func (m Paired[S, E]) Analyze(in ProbeRequest, limits verify.Limits) Analysis {
	var out Analysis
	unknown := func(reason string) Analysis {
		return Analysis{Status: Unknown, Reason: reason, Checked: out.Checked}
	}
	if m.Initial == nil || m.Step == nil || m.Read == nil || m.Check == nil ||
		limits.States <= 0 || limits.Depth < -1 || limits.Timeout <= 0 ||
		(len(in.Events) != 0) != in.Failure.Valid() || len(in.Events) == 0 && in.Failure != (verify.FailureID{}) ||
		len(in.Events) > limits.States || limits.Depth >= 0 && len(in.Events) > limits.Depth {
		return unknown("incomplete paired mutation request")
	}
	deadline := time.Now().Add(limits.Timeout)
	index := make(map[string]E, len(m.Alphabet))
	for _, e := range m.Alphabet {
		name := e.String()
		if _, exists := index[name]; exists || strings.TrimSpace(name) == "" {
			return unknown("invalid or duplicate paired event")
		}
		index[name] = e
	}
	if e, ok := index[m.Site.String()]; !ok || e != m.Site {
		return unknown("unknown mutation event")
	}
	var start pair[S]
	start.a, start.b = m.Initial()
	if start.a != start.b {
		return unknown("different initial states")
	}
	var paths []target[S]
	if in.Failure.Valid() {
		paths = []target[S]{{events: in.Events, want: Detected}}
	} else {
		var search verify.Report
		paths, search = m.search(start, in.Guide, limits)
		if in.Guide {
			out.Checked = search.Checked
		}
		if len(paths) == 0 {
			return unknown(search.Reason)
		}
	}
	remaining := maxProbeBytes
	for _, path := range paths {
		if in.Guide {
			remaining = chargeNames(remaining, path.events)
			if remaining < 0 {
				return unknown("guided probe byte limit")
			}
		}
		p := m.replay(in, index, start, path, deadline)
		if !time.Now().Before(deadline) {
			return unknown("timeout")
		}
		if p.Status != path.want {
			return unknown("paired execution did not reproduce the mutation comparison")
		}
		if in.Guide {
			remaining = chargeNames(remaining, p.ChangedFields) - len(p.Branch) - 3
			if remaining < 0 {
				return unknown("guided probe byte limit")
			}
			out.Probes = append(out.Probes, p)
		}
		out.Status, out.Events, out.At = p.Status, p.Events, p.At
	}
	return out
}

func (m Paired[S, E]) replay(in ProbeRequest, index map[string]E, start pair[S], path target[S], deadline time.Time) Probe {
	invalid := Probe{Status: Unknown}
	var p, local pair[S]
	p.a, p.b = m.Initial()
	if p != start {
		return invalid
	}
	at := -1
	for i, name := range path.events {
		e, ok := index[name]
		if !ok || at >= 0 && e == m.Site || !time.Now().Before(deadline) {
			return invalid
		}
		if a, b := m.Check(p.a, p.b); !a || !b {
			return invalid
		}
		p.a, p.b = m.Step(p.a, p.b, e)
		if at < 0 && (p.a != p.b || i == len(path.events)-1) {
			if e != m.Site && path.want != NotReached {
				return invalid
			}
			at, local = i, p
		}
	}
	if !in.Failure.Valid() && p != path.final {
		return invalid
	}
	branch := path.events[at]
	record := func(subject string, immediate, final S) Trace[S, S, S] {
		read := m.Read(final)
		return Trace[S, S, S]{
			Assessment: verify.Assessment{Subject: subject, Protocol: in.Trial.Protocol, Outcome: verify.Passed},
			Events:     path.events, At: at, Branch: branch, Local: &immediate, Final: &final, Read: &read,
		}
	}
	a := record(in.Trial.Baseline, local.a, p.a)
	b := record(in.Trial.Variant, local.b, p.b)
	left, right := m.Check(p.a, p.b)
	if !left || right == in.Failure.Valid() {
		return invalid
	}
	if *a.Read != p.a || *b.Read != p.b {
		if x, y := m.Check(*a.Read, *b.Read); x != left || y != right {
			return invalid
		}
	}
	if !right {
		b.Assessment.Outcome, b.Assessment.Failure = verify.Failed, in.Failure
	}
	status := Diagnose(in.Trial, m.Site.String(), a, b, m.Read)
	probe := Probe{Status: status, At: at, Branch: branch, Events: path.events}
	if in.Guide && m.ChangedFields != nil && p.a != p.b {
		probe.ChangedFields = m.ChangedFields(p.a, p.b)
	}
	return probe
}
