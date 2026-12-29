package induction

import (
	"maps"
	"slices"

	"github.com/reoring/go4t/explore"
	"github.com/reoring/go4t/verify"
)

// The explorer names events with fmt.Sprint. Bind the original constructor
// spelling to its typed value, not to the ordinal or the mirror's Go name.
type namedEvent[E comparable] struct {
	name  string
	value E
}

func (e namedEvent[E]) String() string { return e.name }

// Reach diagnoses a failure of the requested predicate, never a failed helper.
// Select has already checked the one-step witness. Start a new search from
// initial(), without imposing any of the candidate predicates on transitions.
func Reach[S comparable, E comparable](m Model[S, E], selected Selection, limits verify.Limits) Observation {
	o := Observation{Selection: selected}
	if o.Bound != "" || o.Problem != "" || o.Initial == nil && o.Witness == nil {
		return o
	}
	initial := m.Initial()
	if o.Initial != nil {
		if o.Witness != nil || m.Safe(initial) || !maps.Equal(m.Describe(initial), o.Initial) {
			o.Problem = "unsafe initial state did not reproduce"
			return o
		}
	} else if o.Witness.Failed != m.Target || !m.Safe(initial) {
		o.Problem = "inconsistent safety preservation witness"
		return o
	}
	events := make([]namedEvent[E], len(m.Events))
	for i, value := range m.Events {
		events[i] = namedEvent[E]{name: m.EventNames[i], value: value}
	}
	step := func(s S, e namedEvent[E]) S { return m.Step(s, e.value) }
	search := explore.Search(initial, events, step, m.Safe, limits)
	switch search.Verdict {
	case verify.Counterexample:
		// BFS paths are simple. Replay must fail for the first time at exactly
		// this prefix, not merely somewhere along the same event list.
		replay := explore.Replay(m.Initial(), events, step, m.Safe, search.Events)
		if replay.Verdict != verify.Counterexample || !slices.Equal(search.Events, replay.Events) ||
			replay.Checked != uint64(len(search.Events))+1 || (len(search.Events) == 0) != (o.Initial != nil) {
			o.Problem = "safety counterexample did not reproduce at the same prefix"
			return o
		}
		if o.Initial != nil {
			search.Events = []string{}
		}
	case verify.Bounded:
		o.Bound = "reachability: " + search.Reason
	case verify.Exhaustive:
		if o.Initial != nil {
			o.Problem = "unsafe initial state contradicted by exploration"
			return o
		}
	default:
		o.Problem = "reachability: " + search.Reason
		return o
	}
	o.Reachability = &search
	return o
}
