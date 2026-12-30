// Package simulation runs cooperative actions against one virtual clock.
// It cannot preempt Go code. Callbacks must terminate and honor cancellation.
package simulation

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/reoring/go4t/verify/decision"
)

// Action runs at most once, no earlier than At. Its callback may enqueue
// new actions. IDs are unique within the pending set. The scheduler records
// choices, not I/O data.
type Action struct {
	ID    string
	At    int64
	Fault bool
	Do    func(now int64) ([]Action, error)
}

// Policy fixes the advance mode and the bounds. Zero limits allow no work.
type Policy struct {
	TimeMode   string `json:"time_mode"` // idle, explicit, bounded
	Quantum    int    `json:"quantum"`   // maximum ready steps between forced advances in bounded mode
	MaxSteps   int    `json:"max_steps"`
	MaxPending int    `json:"max_pending"`
	MaxFaults  int    `json:"max_faults"`
	MaxTime    int64  `json:"max_time"`
}

// Tick records one entered action, not the internal clock advances.
type Tick struct {
	At int64  `json:"at"`
	ID string `json:"id"`
}

var ErrLimit = errors.New("SCHEDULE_LIMIT")

const (
	Advance  = "@advance"
	Idle     = "idle"
	Explicit = "explicit"
	Bounded  = "bounded"
)

// Run executes cooperative actions on a fresh clock starting at zero. Limits
// are inclusive. On failure the trace contains only actions actually entered;
// neither automatic nor chosen clock moves count as steps. The caller owns
// the tape (which may span several runs) and all observations made by Do.
func Run(ctx context.Context, incoming []Action, tape *decision.Tape, p Policy) ([]Tick, error) {
	switch p.TimeMode {
	case Idle, Explicit:
	case Bounded:
		if p.Quantum <= 0 {
			return nil, errors.New("bounded time requires a positive quantum")
		}
	default:
		return nil, fmt.Errorf("invalid time mode %q", p.TimeMode)
	}
	if ctx == nil || tape == nil || p.MaxSteps < 0 || p.MaxPending < 0 || p.MaxFaults < 0 || p.MaxTime < 0 {
		return nil, errors.New("missing tape or negative schedule limit")
	}

	pending := make(map[string]Action)
	var ticks []Tick
	var ready []string
	var now int64
	var faults, sinceAdvance int
	for {
		if err := ctx.Err(); err != nil {
			return ticks, err
		}
		if len(incoming) > p.MaxPending-len(pending) {
			return ticks, fmt.Errorf("%w: pending actions exceed %d", ErrLimit, p.MaxPending)
		}
		for _, a := range incoming {
			if a.ID == "" || a.ID == Advance || a.Do == nil || a.At < now {
				return ticks, fmt.Errorf("invalid action %q at %d (now %d)", a.ID, a.At, now)
			}
			if _, exists := pending[a.ID]; exists {
				return ticks, fmt.Errorf("duplicate pending action %q", a.ID)
			}
			pending[a.ID] = a
		}
		incoming = nil
		if len(pending) == 0 {
			return ticks, nil
		}
		if len(ticks) == p.MaxSteps {
			return ticks, fmt.Errorf("%w: steps exceed %d", ErrLimit, p.MaxSteps)
		}

		ready = ready[:0]
		var next int64
		for id, a := range pending {
			if a.At <= now {
				ready = append(ready, id)
			} else if next == 0 || a.At < next {
				next = a.At
			}
		}
		force := p.TimeMode == Bounded && sinceAdvance >= p.Quantum
		automatic := p.TimeMode != Explicit && next > now && (len(ready) == 0 || force)
		id := Advance
		if !automatic {
			slices.Sort(ready)
			if p.TimeMode == Explicit && next > now {
				ready = append(ready, Advance)
			}
			i, err := tape.Choose("ready", ready)
			if err != nil {
				return ticks, err
			}
			id = ready[i]
		}
		if id == Advance {
			if next > p.MaxTime {
				return ticks, fmt.Errorf("%w: time exceeds %d", ErrLimit, p.MaxTime)
			}
			now, sinceAdvance = next, 0
			continue
		}

		a := pending[id]
		if a.Fault {
			if faults == p.MaxFaults {
				return ticks, fmt.Errorf("%w: faults exceed %d", ErrLimit, p.MaxFaults)
			}
			faults++
		}
		if err := ctx.Err(); err != nil {
			return ticks, err
		}
		delete(pending, id) // An actor may reschedule itself under the same ID.
		ticks = append(ticks, Tick{At: now, ID: id})
		sinceAdvance++
		var err error
		incoming, err = a.Do(now)
		if err != nil {
			return ticks, err
		}
	}
}
