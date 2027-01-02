// Package machinesynth derives a unique finite step function from history
// requirements. Only explicit synthesis may execute a model.
package machinesynth

import "fmt"

const (
	MaxRows   = 16_384
	MaxTables = 1_000_000
)

func tableCount(states, events int) (int, error) {
	if states < 1 || events < 1 {
		return 0, fmt.Errorf("expected nonempty State and Event enums")
	}
	if states > MaxRows/events {
		return 0, fmt.Errorf("BOUNDED: more than %d rows", MaxRows)
	}
	total := 1
	for range states * events {
		if total > MaxTables/states {
			return 0, fmt.Errorf("BOUNDED: more than %d candidate tables", MaxTables)
		}
		total *= states
	}
	return total, nil
}

// domains uses declaration order, bound through the checked Go export table.
type domains struct {
	States, Events []string
}

// oracle contains the complete observation of the five pure model functions.
// Retain is indexed by (source, destination); Safe and Receipt by
// (prior, source, event, destination), false first, last index fastest.
type oracle struct {
	domains
	Initial                     int
	Goal, Retain, Safe, Receipt []bool
	transitions                 []int // required next by row; -1 for free rows, nil if none are fixed
}

// implementation is a total table, state-major, with a separate initial value.
type implementation struct {
	Initial int
	Next    []int
}

// Counts describes completed candidate checks, not a claim of uniqueness
// unless the whole search finished.
type Counts struct {
	Tables    int `json:"tables"`
	ReachPass int `json:"reach_pass"`
	Solutions int `json:"solutions"`
}

// Coverage records the reachable product of state and prior history bit for
// the emitted implementation, and a replayed path to the goal.
type Coverage struct {
	States uint64         `json:"states"`
	Edges  uint64         `json:"edges"`
	Goal   []string       `json:"goal"`
	Pairs  []ProductState `json:"pairs"`
}

// ProductState identifies a reachable prefix, before consuming the next event.
type ProductState struct {
	State string `json:"state"`
	Prior bool   `json:"prior"`
}
