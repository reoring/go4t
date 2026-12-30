package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"time"

	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify/temporal"
)

type progressReduction struct {
	name, mode string
	options    temporal.Options
}

func registerProgressReduction(f *flag.FlagSet) *progressReduction {
	p := new(progressReduction)
	f.StringVar(&p.name, "progress", "", "response property in a progress report")
	f.StringVar(&p.mode, "fairness", "none", "original fairness mode: none or declared")
	f.IntVar(&p.options.States, "states", 100000, "original state limit")
	f.IntVar(&p.options.Depth, "depth", -1, "original depth limit")
	f.IntVar(&p.options.Edges, "edges", 2000000, "original edge limit")
	return p
}

func (p *progressReduction) selected(f *flag.FlagSet) bool {
	selected := false
	f.Visit(func(v *flag.Flag) {
		switch v.Name {
		case "progress", "fairness", "states", "depth", "edges":
			selected = true
		}
	})
	return selected
}

func (p *progressReduction) run(f *flag.FlagSet, req verification.ProgressRequest, output string, budget int, timeout time.Duration, recheck func() error) error {
	bad := false
	f.Visit(func(v *flag.Flag) {
		if v.Name == "invariant" || v.Value.String() == "" {
			bad = true
		}
	})
	if bad || !validName(p.name) || p.options.States < 0 || p.options.Depth < -1 || p.options.Edges < 0 || p.mode != "none" && p.mode != "declared" {
		return errors.New("shrink: expected a progress property, original bounds and fairness, and --witness FILE instead of --invariant")
	}
	p.options.Timeout = timeout
	req.Name, req.Mode, req.Options = p.name, p.mode, p.options
	result, err := verification.ReduceProgress(context.Background(), req, budget)
	if err != nil {
		return err
	}
	if err := recheck(); err != nil {
		return err
	}
	if output != "" {
		trace, err := json.Marshal(result.Report)
		if err != nil {
			return err
		}
		evidence, err := json.Marshal(result)
		if err != nil {
			return err
		}
		if err := publishReview("shrink", output, map[string][]byte{"witness.json": append(trace, '\n'), "evidence.json": append(evidence, '\n')}, recheck); err != nil {
			return err
		}
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
