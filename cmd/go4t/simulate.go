package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/simulation"
)

func runSimulate(f *flag.FlagSet, args []string) error {
	var req verification.SimulationRequest
	var output, replay string
	p := &req.Options.Policy
	f.StringVar(&req.Options.Scenario, "scenario", "", "declared scenario name")
	guide := f.String("guide", "", "declared state feedback plan")
	trials := f.Int("trials", 0, "guided schedule trials")
	f.Uint64Var(&req.Options.Seed, "seed", 1, "schedule seed")
	f.StringVar(&p.TimeMode, "time-mode", simulation.Idle, "idle, explicit or bounded")
	f.IntVar(&p.Quantum, "quantum", 1, "ready steps before a bounded clock advance")
	f.IntVar(&p.MaxSteps, "steps", 1000, "maximum entered actions")
	f.IntVar(&p.MaxPending, "max-pending", 1000, "maximum pending actions")
	f.IntVar(&p.MaxFaults, "max-faults", 1000, "maximum fault actions")
	f.Int64Var(&p.MaxTime, "max-time", math.MaxInt64, "last virtual tick")
	f.DurationVar(&req.Options.Timeout, "timeout", 30*time.Second, "execution timeout")
	f.StringVar(&output, "emit-evidence", "", "new directory for complete simulation evidence")
	f.StringVar(&replay, "replay", "", "reproduce a simulation evidence directory")
	f.VisitAll(func(v *flag.Flag) { v.Value = &propertyFlag{Value: v.Value} })
	if err := f.Parse(args); err != nil {
		return fmt.Errorf("simulate: %w", err)
	}
	var invalid string
	var trialsSet bool
	f.Visit(func(v *flag.Flag) {
		if v.Name == "trials" {
			trialsSet = true
		}
		if strings.TrimSpace(v.Value.String()) == "" {
			invalid = v.Name
		}
	})
	if invalid != "" {
		return fmt.Errorf("simulate: empty --%s", invalid)
	}
	if f.NArg() != 1 || replay == "" && !validName(req.Options.Scenario) || replay != "" && f.NFlag() != 1 {
		return errors.New("simulate: expected one model and --scenario NAME or --replay DIR alone")
	}
	if *guide != "" || trialsSet {
		if !validName(*guide) || strings.HasPrefix(*guide, "_") || *trials < 1 || *trials > verification.MaxSimulationTrials {
			return fmt.Errorf("simulate: expected --guide NAME and --trials in 1..%d", verification.MaxSimulationTrials)
		}
	}
	input := f.Arg(0)
	if output != "" {
		if err := reviewDestination("simulate", input, output); err != nil {
			return err
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var err error
	if replay != "" {
		req.Replay, err = readSimulationEvidence(replay)
		if err != nil {
			return err
		}
	}
	req.Modules, err = parseFiles([]string{input})
	if err != nil {
		return err
	}
	req.SourceDigest, err = modelDigest(req.Modules)
	if err != nil {
		return err
	}
	req.Program, err = checkFiles(req.Modules, false)
	if err != nil {
		return err
	}
	req.Tool, err = bindingBinaryIdentity()
	if err != nil {
		return err
	}
	var report any
	var selected *verification.SimulationReport
	var verdict verify.Verdict
	if *guide != "" {
		g, err := verification.SimulateGuided(ctx, req, *guide, *trials)
		if err != nil {
			return fmt.Errorf("simulate: %w", err)
		}
		report, selected, verdict = g, g.Selected, g.Verdict
	} else {
		r, err := verification.Simulate(ctx, req)
		if err != nil {
			return fmt.Errorf("simulate: %w", err)
		}
		report, selected, verdict = r, &r, r.Verdict
	}
	data, err := abstractJSON(report)
	if err != nil {
		return err
	}
	recheck := func() error {
		current, err := parseFiles([]string{input})
		if err != nil {
			return err
		}
		if digest, err := modelDigest(current); err != nil || digest != req.SourceDigest {
			return errors.New("simulate: model changed during execution")
		}
		if replay != "" {
			if after, err := readSimulationEvidence(replay); err != nil || !bytes.Equal(after, req.Replay) {
				return errors.New("simulate: evidence changed during replay")
			}
		}
		return ctx.Err()
	}
	if output != "" && (verdict == verify.Tested || verdict == verify.Counterexample) {
		evidence := data
		if *guide != "" {
			evidence, err = abstractJSON(selected)
			if err != nil {
				return err
			}
		}
		if len(evidence) > maxSimulationEvidence {
			return errors.New("simulate: evidence exceeds 64 MiB")
		}
		if err := publishReview("simulate", output, map[string][]byte{"evidence.json": evidence}, recheck); err != nil {
			return err
		}
	} else if err := recheck(); err != nil {
		return err
	}
	if _, err := os.Stdout.Write(data); err != nil {
		return err
	}
	if verdict != verify.Tested {
		return exitStatus(1)
	}
	return nil
}

const maxSimulationEvidence = 64 << 20

func readSimulationEvidence(dir string) ([]byte, error) {
	dir = filepath.Clean(dir)
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return nil, errors.New("simulate: expected a simulation evidence directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "evidence.json" {
		return nil, errors.New("simulate: expected only evidence.json in the replay directory")
	}
	info, err := entries[0].Info()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxSimulationEvidence {
		return nil, errors.New("simulate: expected a regular evidence.json of at most 64 MiB")
	}
	return os.ReadFile(filepath.Join(dir, "evidence.json"))
}
