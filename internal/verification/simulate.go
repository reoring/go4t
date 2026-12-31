package verification

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/guidance"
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

const MaxSimulationTrials = 100000

// GuidedSimulationReport describes the sample, not a new replay format.
// Only Selected may be published and strictly replayed as evidence.
type GuidedSimulationReport struct {
	SimulationOptions
	Guide            string                `json:"guide"`
	Trials           int                   `json:"trials"`
	Verdict          verify.Verdict        `json:"verdict"`
	Reason           string                `json:"reason,omitempty"`
	Stats            simulation.GuideStats `json:"stats"`
	SelectedFeedback *guidance.Feedback    `json:"selected_feedback,omitempty"`
	Selected         *SimulationReport     `json:"selected,omitempty"`
}

func SimulateGuided(ctx context.Context, req SimulationRequest, guide string, trials int) (GuidedSimulationReport, error) {
	g := GuidedSimulationReport{SimulationOptions: req.Options, Guide: guide, Trials: trials}
	if req.Replay != nil || !token.IsIdentifier(guide) || strings.HasPrefix(guide, "_") || trials < 1 || trials > MaxSimulationTrials {
		return g, fmt.Errorf("expected --guide NAME and --trials in 1..%d without --replay", MaxSimulationTrials)
	}
	r, err := simulate(ctx, req, &g)
	if err == nil {
		g.Verdict, g.Reason = r.Verdict, r.Reason
		if r.Verdict != verify.Bounded {
			g.Selected = &r
		}
	}
	return g, err
}

func Simulate(ctx context.Context, req SimulationRequest) (SimulationReport, error) {
	return simulate(ctx, req, nil)
}

func simulationProtocol(options SimulationOptions, plan simulationPlan) (string, error) {
	protocol, err := json.Marshal(struct {
		SimulationOptions
		simulationPlan
	}{options, plan})
	if err != nil {
		return "", err
	}
	return contract.Fingerprint(simulationArtifact, string(protocol)), nil
}

func simulate(ctx context.Context, req SimulationRequest, guided *GuidedSimulationReport) (SimulationReport, error) {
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
	var guide string
	if guided != nil {
		guide = guided.Guide
	}
	plan, err := resolveSimulation(req, guide)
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
	r = SimulationReport{Artifact: simulationArtifact, Tool: req.Tool, SourceDigest: req.SourceDigest, Invariant: plan.Invariant, SimulationOptions: req.Options}
	r.Subject = contract.Fingerprint(simulationArtifact, req.Tool, req.SourceDigest, string(env))
	r.Protocol, err = simulationProtocol(r.SimulationOptions, plan)
	if err != nil {
		return r, err
	}
	input := simulationInput{Seed: r.Seed, Policy: r.Policy, Actions: plan.Actions}
	if guided != nil {
		input.Guide = &simulationGuidance{Options: simulation.GuideOptions{
			Subject: r.Subject, Protocol: contract.Fingerprint("go4t-simulate-guide-v1", r.Protocol, guide, strconv.Itoa(guided.Trials)),
			Seed: r.Seed, Trials: guided.Trials, CorpusLimit: 32,
		}}
		for _, goal := range plan.Goals {
			input.Guide.Names = append(input.Guide.Names, goal.Name)
		}
	}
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
	if out.Nondeterministic {
		return r, simulation.ErrNondeterministic
	}
	if guided != nil {
		stats := out.Stats
		guided.Stats = stats
		if out.Verdict == verify.Bounded {
			guided.Stats.SelectedTrial = 0
			r.Verdict, r.Reason = out.Verdict, out.Reason
			return r, nil
		}
		if stats.Confirmed < 1 || stats.Confirmed > guided.Trials || stats.Fresh < 1 || stats.Branched < 0 ||
			stats.Fresh+stats.Branched != stats.Confirmed || stats.SelectedTrial < 1 || stats.SelectedTrial > stats.Confirmed ||
			out.Verdict == verify.Tested && stats.Confirmed != guided.Trials ||
			out.Verdict == verify.Counterexample && stats.SelectedTrial != stats.Confirmed {
			return r, errors.New("incomplete guided simulation result")
		}
		guided.SelectedFeedback = &out.Feedback
		// The campaign seed belongs to the aggregate. Pin the actual draw's
		// seed on the ordinary receipt, whose replay consumes only decisions.
		if stats.SelectedTrial != 1 {
			r.Seed += uint64(stats.SelectedTrial - 1)
			r.Protocol, err = simulationProtocol(r.SimulationOptions, plan)
			if err != nil {
				return r, err
			}
		}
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
	// Resolve exact source names only. A colliding generated wrapper may
	// have a suffix; never substitute another function by capitalization.
	fn := pkg.Exports.Functions
	for _, name := range []string{"initial", "step", plan.Invariant} {
		if !token.IsIdentifier(fn[name]) || !token.IsExported(fn[name]) {
			return fmt.Errorf("no exported go4t function %q", name)
		}
	}
	events := pkg.Exports.Variants["Event"]
	if len(events) != len(plan.Events) {
		return errors.New("Event mirror does not cover the scenario alphabet")
	}
	var call strings.Builder
	if len(plan.Goals) == 0 {
		fmt.Fprintf(&call, "scenario.RunSimulation(candidate.%s(), ", fn["initial"])
	} else {
		fmt.Fprintf(&call, "scenario.RunGuidedSimulation(candidate.%s, ", fn["initial"])
	}
	call.WriteString("[]candidate.Event{")
	for i, event := range events {
		if !event.Enum || event.Source != plan.Events[i] {
			return fmt.Errorf("invalid Event mirror for %q", plan.Events[i])
		}
		fmt.Fprintf(&call, "candidate.%s,", event.Name)
	}
	fmt.Fprintf(&call, "}, candidate.%s, candidate.%s", fn["step"], fn[plan.Invariant])
	for _, goal := range plan.Goals {
		if !token.IsIdentifier(fn[goal.Name]) || !token.IsExported(fn[goal.Name]) {
			return fmt.Errorf("no exported go4t function %q", goal.Name)
		}
		var field string
		switch goal.Kind {
		case "target":
			field = "Target"
		case "maximize":
			field = "Maximize"
		case "minimize":
			field = "Minimize"
		}
		fmt.Fprintf(&call, ", simulation.Goal[candidate.State]{%s:candidate.%s}", field, fn[goal.Name])
	}
	call.WriteByte(')')
	if err := module.WritePackage("scenario", map[string][]byte{"runner.go": simulationRunner}); err != nil {
		return err
	}
	var imports string
	if len(plan.Goals) > 0 {
		imports = `"github.com/reoring/go4t/verify/simulation"`
	}
	return module.Build(ctx, `package main
import (
 candidate "go4trun/candidate"
 scenario "go4trun/scenario"
 `+imports+`
)
func main() { `+call.String()+` }
`)
}
