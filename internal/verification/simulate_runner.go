package verification

// This file is also compiled in the private model module. Only the checked
// model supplies Go identifiers; the driver receives data, never expressions.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/simulation"
)

type scheduledAction struct {
	ID    string
	At    int64
	Event string
	Index int
	Fault bool
}

type simulationInput struct {
	Seed    uint64
	Policy  simulation.Policy
	Actions []scheduledAction
	Replay  *decision.Witness `json:",omitempty"`
}

// The initial observation has no action. At is the actual entry time, not
// necessarily the declared release time. Do not publish raw model state.
type SimulationObservation struct {
	At    int64  `json:"at"`
	ID    string `json:"id,omitempty"`
	Event string `json:"event,omitempty"`
	Fault bool   `json:"fault,omitempty"`
	State string `json:"state_sha256"`
	Safe  bool   `json:"safe"`
}

type SimulationResult struct {
	Verdict      verify.Verdict          `json:"verdict"`
	Reason       string                  `json:"reason,omitempty"`
	Observations []SimulationObservation `json:"observations"`
}

type simulationResponse struct {
	SimulationResult
	Choices []decision.Choice `json:"choices,omitempty"`
	Drift   string            `json:"drift,omitempty"`
}

// RunSimulation is the entry point of the private binary. The invoking
// process owns cancellation and the execution deadline, including model code.
func RunSimulation[S, E any](state S, events []E, step func(S, E) S, safe func(S) bool) {
	var input simulationInput
	if err := json.NewDecoder(os.Stdin).Decode(&input); err != nil {
		panic(err)
	}
	var tape *decision.Tape
	if input.Replay != nil {
		tape = decision.Strict(input.Replay.Choices)
	} else {
		tape = decision.Generate(input.Seed, nil)
	}
	var out simulationResponse
	unsafe := errors.New("invariant violated")
	observe := func(now int64, a scheduledAction) error {
		data, err := json.Marshal(state)
		if err != nil {
			return err
		}
		h := sha256.Sum256(data)
		ok := safe(state)
		out.Observations = append(out.Observations, SimulationObservation{
			At: now, ID: a.ID, Event: a.Event, Fault: a.Fault, State: hex.EncodeToString(h[:]), Safe: ok,
		})
		if !ok {
			return unsafe
		}
		return nil
	}
	err := observe(0, scheduledAction{})
	if err == nil {
		actions := make([]simulation.Action, len(input.Actions))
		for i, a := range input.Actions {
			actions[i] = simulation.Action{ID: a.ID, At: a.At, Fault: a.Fault, Do: func(now int64) ([]simulation.Action, error) {
				state = step(state, events[a.Index])
				return nil, observe(now, a)
			}}
		}
		_, err = simulation.Run(context.Background(), actions, tape, input.Policy)
	}
	// Even an unsafe initial state consumes a complete (empty) tape.
	switch drift := tape.Finish(); {
	case drift != nil:
		out.Drift = drift.Error()
	case err == nil:
		out.Verdict = verify.Tested
	case err == unsafe:
		out.Verdict, out.Reason = verify.Counterexample, err.Error()
	case errors.Is(err, simulation.ErrLimit):
		out.Verdict, out.Reason = verify.Bounded, err.Error()
	default:
		panic(err)
	}
	if input.Replay == nil {
		out.Choices = tape.Entries()
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		panic(err)
	}
}
