//go:build ignore

// Compiled in a private module with the actual go4t exports by TestRoles.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"

	"github.com/reoring/go4t/explore"
	"github.com/reoring/go4t/verify"
	"go4trun/left"
	"go4trun/right"
	"go4trun/seal"
	"go4trun/writer"
)

type roleAction[E any] struct {
	at    int
	event E
}

func (a roleAction[E]) String() string { return fmt.Sprintf("%v@%d", a.event, a.at) }

// Only the first n entries of each fixed-size array belong to the population.
// Keep the position in the event label even when two local states are equal.
func roleRun[S comparable, E any](n int, initial S, events []E, step func(S, int, E) S, safe func(S) bool) verify.Report {
	labels := make([]roleAction[E], 0, n*len(events))
	for i := range n {
		for _, e := range events {
			labels = append(labels, roleAction[E]{i, e})
		}
	}
	edge := func(s S, a roleAction[E]) S { return step(s, a.at, a.event) }
	if len(os.Args) > 3 {
		return explore.Replay(initial, labels, edge, safe, os.Args[3:])
	}
	return explore.Search(initial, labels, edge, safe, verify.Limits{Depth: -1, States: 1000})
}

func roleWriter(n int, local bool) verify.Report {
	type state struct {
		busy    bool
		workers [3]writer.Worker
	}
	here := writer.PositionHere{}
	next := writer.PositionNext{F0: here}
	positions := [...]writer.Position{here, next, writer.PositionNext{F0: next}}
	events := []writer.Event{writer.EventAcquire, writer.EventRelease, writer.EventRetryRelease}
	step := func(s state, at int, e writer.Event) state {
		next := writer.Advance(s.workers[:n], s.busy, positions[at], e)
		if len(next.Workers) != n {
			panic("writer changed population size")
		}
		s.busy = next.Busy
		copy(s.workers[:n], next.Workers)
		return s
	}
	// Do not stop the exclusion search on a broken auxiliary invariant.
	safe := func(s state) bool {
		if local {
			return writer.AllLocal(s.busy, s.workers[:n])
		}
		return writer.AllPairs(s.workers[:n])
	}
	var initial state
	for i := range n {
		initial.workers[i] = writer.WorkerIdle
	}
	return roleRun(n, initial, events, step, safe)
}

func roleSeal(n int) verify.Report {
	type state struct {
		flags  seal.Flags
		active [3]bool
	}
	step := func(s state, at int, e seal.Event) state {
		s.flags, s.active[at] = seal.FlagsAfter(s.flags, s.active[at], e), seal.ActiveAfter(s.flags, s.active[at], e)
		return s
	}
	safe := func(s state) bool {
		seen := false
		for _, active := range s.active[:n] {
			if s.flags.Sealed && active && seen {
				return false
			}
			seen = seen || active
		}
		return true
	}
	return roleRun(n, state{}, []seal.Event{seal.EventActivate, seal.EventSeal}, step, safe)
}

func roleDirection[R comparable](n int, waiting R, promote func(R) R, ordered func(R, R) bool) verify.Report {
	var initial [3]R
	for i := range n {
		initial[i] = waiting
	}
	step := func(s [3]R, at int, _ string) [3]R {
		s[at] = promote(s[at])
		return s
	}
	safe := func(s [3]R) bool {
		for j := range n {
			for i := range j {
				if !ordered(s[i], s[j]) {
					return false
				}
			}
		}
		return true
	}
	return roleRun(n, initial, []string{"Promote"}, step, safe)
}

func main() {
	n, err := strconv.Atoi(os.Args[1])
	if err != nil || n < 1 || n > 3 {
		panic("expected a population of 1, 2 or 3")
	}
	var r verify.Report
	switch os.Args[2] {
	case "writerLocal", "writerPair":
		r = roleWriter(n, os.Args[2] == "writerLocal")
	case "sealPair":
		r = roleSeal(n)
	case "directedLeft":
		r = roleDirection(n, left.RankWaiting, left.Promote, left.Ordered)
	case "directedRight":
		r = roleDirection(n, right.RankWaiting, right.Promote, right.Ordered)
	default:
		panic("unknown safety property")
	}
	if err := json.NewEncoder(os.Stdout).Encode(r); err != nil {
		panic(err)
	}
}
