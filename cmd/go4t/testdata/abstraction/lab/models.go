package lab

import (
	"fmt"

	f "go4trun/finalizer"
	m "go4trun/refinement"
)

// Enumerate these known finite value models once per fixture. Preserve the
// actual states, not just the sequence of labels, for fresh checker calls.
func reach[S comparable](initial S, events []string, label func(S) Label, step func(S, int) (S, string, bool)) (Source, []S) {
	states := []S{initial}
	ids := map[S]int{initial: 0}
	for i := 0; i < len(states); i++ {
		for e := range events {
			n, _, _ := step(states[i], e)
			if _, known := ids[n]; !known {
				ids[n] = len(states)
				states = append(states, n)
			}
		}
	}
	return Source{Events: events, States: len(states), Label: func(i int) Label { return label(states[i]) }, Step: func(i, e int) Edge {
		n, out, taken := step(states[i], e)
		id, ok := ids[n]
		if !ok {
			panic("successor outside reachable model")
		}
		return Edge{To: id, Output: out, Taken: taken}
	}}, states
}

func marks(t m.Trace) string { return fmt.Sprintf("%v/%d", t.Marks, t.Calls) }

func worker(runningOnly bool) (Source, []m.Local) {
	events := []m.Input{m.InputWake, m.InputSend, m.InputStop, m.InputSeal, m.InputArrive}
	return reach(m.InitialLocal(), names(events), func(s m.Local) Label {
		return Label{Safe: m.SafeLocal(s)}
	}, func(s m.Local, i int) (m.Local, string, bool) {
		if runningOnly && events[i] == m.InputSend && s.Worker.Mode != m.ModeRunning {
			return s, marks(m.Trace{}), false
		}
		r := m.LocalStep(s, events[i], m.FaultCorrect)
		return r.F0, marks(r.F1), false
	})
}

func names[T fmt.Stringer](events []T) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = e.String()
	}
	return out
}

// refresh = 0 (original), 1 (+ RefreshUID), 2 (+ RefreshVersion as well).
func release(refresh int) (Source, []m.Detail) {
	commands := []m.Command{m.CommandDelete, m.CommandPass, m.CommandChangeUID, m.CommandChangeVersion, m.CommandPatch}
	events := append(names(commands), []string{"RefreshUID", "RefreshVersion"}[:refresh]...)
	return reach(m.InitialDetail(), events, func(s m.Detail) Label {
		return Label{Observation: fmt.Sprint(s.Held), Safe: m.SafeDetail(s)}
	}, func(s m.Detail, i int) (m.Detail, string, bool) {
		if i < len(commands) {
			r := m.DetailStep(s, commands[i], m.FaultCorrect)
			return r.F0, marks(r.F1), false
		}
		if s.Armed {
			if events[i] == "RefreshUID" {
				s.UidMatches = true
			} else {
				s.VersionMatches = true
			}
		}
		return s, marks(m.Trace{}), false
	})
}

var finalEvents = []f.Event{f.EventObserve, f.EventSubmit, f.EventAuthorize, f.EventDeliverApply, f.EventDeliverClose, f.EventFinishClose, f.EventReceiveReply, f.EventLoseReply, f.EventDelete, f.EventLoseDatabase, f.EventEditSpec, f.EventReadFailed, f.EventRestart, f.EventReplace, f.EventStaleRead}

func finalizer(p Profile) (Source, []f.State) {
	return reach(f.Initial(), names(finalEvents), func(s f.State) Label {
		var l Label
		if p&Safety != 0 {
			l.Safe = f.Safe(s)
		}
		if p&Observation != 0 {
			l.Observation = fmt.Sprint(f.Boundary(s))
		}
		if p&Reply != 0 {
			l.Observation += fmt.Sprint("/reply=", s.Reply)
		}
		if p&Temporal != 0 {
			l.Trigger, l.Goal = f.Deleting(s), f.Released(s)
			for i, e := range finalEvents {
				if f.CleanupTaken(s, e, f.Step(s, e)) {
					l.Enabled |= 1 << i
				}
			}
		}
		return l
	}, func(s f.State, i int) (f.State, string, bool) {
		e := finalEvents[i]
		n := f.Step(s, e)
		var out string
		if p&Effects != 0 {
			out = fmt.Sprint(f.Required(s, e, n))
		}
		return n, out, p&Temporal != 0 && f.CleanupTaken(s, e, n)
	})
}
