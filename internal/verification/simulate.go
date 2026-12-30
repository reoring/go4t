package verification

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/simulation"
)

const simulationArtifact = "go4t-simulate-v1"

//go:embed simulate_runner.go
var simulationRunner []byte

type SimulationOptions struct {
	Scenario string            `json:"scenario"`
	Seed     uint64            `json:"seed,string"`
	Policy   simulation.Policy `json:"policy"`
	Timeout  time.Duration     `json:"timeout"`
}

type SimulationRequest struct {
	Modules            []*ast.Module
	Program            *types.Program
	SourceDigest, Tool string
	Options            SimulationOptions
	Replay             []byte
}

type SimulationReport struct {
	Artifact     string `json:"artifact"`
	Tool         string `json:"tool"`
	SourceDigest string `json:"model_sha256"`
	Invariant    string `json:"invariant"`
	SimulationOptions
	decision.Witness
	SimulationResult
}

func (o SimulationOptions) validate() error {
	p := o.Policy
	if o.Timeout <= 0 || p.MaxSteps <= 0 || p.MaxPending <= 0 || p.MaxFaults <= 0 || p.MaxTime <= 0 || p.Quantum <= 0 {
		return errors.New("expected positive simulation limits, quantum and timeout")
	}
	if p.TimeMode != simulation.Idle && p.TimeMode != simulation.Bounded && p.TimeMode != simulation.Explicit {
		return errors.New("expected --time-mode idle, explicit or bounded")
	}
	return nil
}

func Simulate(ctx context.Context, req SimulationRequest) (SimulationReport, error) {
	var r, saved SimulationReport
	if err := ctx.Err(); err != nil {
		return r, err
	}
	if req.Program == nil || len(req.Program.Modules) == 0 || len(req.Modules) == 0 || req.Program.Modules[len(req.Program.Modules)-1].Path != req.Modules[len(req.Modules)-1].Path {
		return r, errors.New("expected a checked model and its scenario directives")
	}
	if req.Replay != nil {
		if err := contract.DecodeStrict(req.Replay, &saved); err != nil {
			return r, fmt.Errorf("invalid simulation evidence: %w", err)
		}
		// Distinguish omitted required zeroes (at, safe, seed) from their
		// actual values, as well as rejecting incomplete or bounded runs.
		canonical, err := json.Marshal(saved)
		if err != nil || !bytes.Equal(bytes.TrimSpace(req.Replay), canonical) || saved.Choices == nil || len(saved.Observations) == 0 ||
			saved.Verdict != verify.Tested && saved.Verdict != verify.Counterexample {
			return r, errors.New("expected complete canonical simulation evidence")
		}
		if saved.Artifact != simulationArtifact || saved.Tool != req.Tool || saved.SourceDigest != req.SourceDigest {
			return r, fmt.Errorf("%w: expected the original tool and model", decision.ErrDrift)
		}
		req.Options = saved.SimulationOptions
	}
	if err := req.Options.validate(); err != nil {
		return r, err
	}
	plan, err := resolveSimulation(req)
	if err != nil {
		return r, err
	}
	module, err := driver.New()
	if err != nil {
		return r, err
	}
	defer module.Close()
	env, err := modelEnvironment(ctx, module.Dir)
	if err != nil {
		if ctx.Err() != nil {
			return r, ctx.Err()
		}
		return r, err
	}
	protocol, err := json.Marshal(struct {
		SimulationOptions
		simulationPlan
	}{req.Options, plan})
	if err != nil {
		return r, err
	}
	r = SimulationReport{Artifact: simulationArtifact, Tool: req.Tool, SourceDigest: req.SourceDigest, Invariant: plan.Invariant, SimulationOptions: req.Options}
	r.Subject = contract.Fingerprint(simulationArtifact, req.Tool, req.SourceDigest, string(env))
	r.Protocol = contract.Fingerprint(simulationArtifact, string(protocol))
	input := simulationInput{Seed: r.Seed, Policy: r.Policy, Actions: plan.Actions}
	if req.Replay != nil {
		if saved.Subject != r.Subject || saved.Protocol != r.Protocol || saved.Invariant != r.Invariant {
			return r, fmt.Errorf("%w: expected the original build, scenario and options", decision.ErrDrift)
		}
		// Timing and measurements stay here, outside the executable.
		input.Replay = &saved.Witness
	}
	if err := buildSimulation(ctx, module, req.Program, plan); err != nil {
		return r, err
	}
	data, err := json.Marshal(input)
	if err != nil {
		return r, err
	}
	var out simulationResponse
	err = module.RunJSON(ctx, r.Timeout, data, &out)
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		r.Verdict, r.Reason = verify.Bounded, "execution timeout"
		r.Choices, r.Observations = []decision.Choice{}, []SimulationObservation{}
		return r, nil
	}
	if err != nil {
		return r, err
	}
	if out.Drift != "" {
		return r, fmt.Errorf("%w: %s", decision.ErrDrift, strings.TrimPrefix(out.Drift, decision.ErrDrift.Error()+" "))
	}
	if len(out.Observations) == 0 || out.Verdict != verify.Tested && out.Verdict != verify.Counterexample && out.Verdict != verify.Bounded {
		return r, errors.New("invalid simulation result")
	}
	r.SimulationResult, r.Choices = out.SimulationResult, out.Choices
	if req.Replay != nil {
		if saved.Verdict != r.Verdict || saved.Reason != r.Reason || !slices.Equal(saved.Observations, r.Observations) {
			return r, fmt.Errorf("%w: simulation outcome, observation or timing differs on replay", simulation.ErrNondeterministic)
		}
		r.Choices = saved.Choices
	}
	if r.Choices == nil {
		r.Choices = []decision.Choice{}
	}
	return r, nil
}

func buildSimulation(ctx context.Context, module *driver.Module, program *types.Program, plan simulationPlan) error {
	pkg, err := generate(module, program)
	if err != nil {
		return err
	}
	_, _, inputs, err := safetyInputs(pkg.Exports)
	if err != nil {
		return err
	}
	events := pkg.Exports.Variants["Event"]
	if len(events) != len(plan.Events) {
		return errors.New("Event mirror does not cover the scenario alphabet")
	}
	for i, event := range events {
		if !event.Enum || event.Source != plan.Events[i] {
			return fmt.Errorf("invalid Event mirror for %q", plan.Events[i])
		}
	}
	invariant := pkg.Exports.Functions[plan.Invariant]
	if invariant == "" {
		return fmt.Errorf("no exported go4t function %q", plan.Invariant)
	}
	if err := module.WritePackage("scenario", map[string][]byte{"runner.go": simulationRunner}); err != nil {
		return err
	}
	return module.Build(ctx, `package main
import (
 candidate "go4trun/candidate"
 scenario "go4trun/scenario"
)
func main() { scenario.RunSimulation(`+inputs+`, candidate.`+invariant+`) }
`)
}
