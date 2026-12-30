package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"

	"github.com/reoring/go4t/internal/population"
	"github.com/reoring/go4t/verify"
	engine "github.com/reoring/go4t/verify/population"
)

type populationOptions struct {
	name   string
	search engine.Search
}

func (p *populationOptions) register(flags *flag.FlagSet, explore bool) {
	flags.Func("population", "named homogeneous population", func(name string) error {
		if !validName(name) || p.name != "" {
			return errors.New("expected one population name")
		}
		p.name = name
		return nil
	})
	if !explore {
		return
	}
	flags.Func("size", "number of participants", func(value string) error {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > engine.MaxSize || p.search.Size != 0 {
			return fmt.Errorf("expected one size between 1 and %d", engine.MaxSize)
		}
		p.search.Size = n
		return nil
	})
	flags.Func("symmetry", "auto: explore representative states", func(value string) error {
		if value != "auto" || p.search.Symmetry {
			return errors.New("expected --symmetry auto once")
		}
		p.search.Symmetry = true
		return nil
	})
}

func (p *populationOptions) validate(flags *flag.FlagSet) error {
	if p.name == "" {
		if p.search.Size != 0 || p.search.Symmetry {
			return errors.New("--size and --symmetry require --population")
		}
		return nil
	}
	var err error
	var replay, depth bool
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "composition", "invariant", "contract", "receipt", "save-test":
			err = fmt.Errorf("--%s cannot be combined with --population", f.Name)
		case "depth":
			depth = true
		case "replay":
			replay = true
			if f.Value.String() == "" {
				err = errors.New("expected a nonempty --replay path")
			}
		}
	})
	if err != nil {
		return err
	}
	if flags.Name() == "explore" && p.search.Size == 0 {
		return errors.New("explore --population requires --size N")
	}
	if replay && (depth || p.search.Symmetry) {
		return errors.New("population replay uses concrete actors and the complete trace, not --symmetry or --depth")
	}
	return nil
}

func runPopulation(input string, req population.Request, search *engine.Search, replay, out string) error {
	var err error
	req.Files, err = modelFiles(input)
	if err != nil {
		return err
	}
	if out != "" {
		if err := reviewDestination("prove", input, out); err != nil {
			return err
		}
	}
	var data []byte
	if replay != "" {
		if data, err = os.ReadFile(replay); err != nil {
			return err
		}
	}
	if req.Tool, err = bindingBinaryIdentity(); err != nil {
		return err
	}
	report, err := population.Run(context.Background(), req, search, data)
	if err != nil {
		return diagnostic(input, err)
	}
	if search == nil {
		var source []byte
		if report.Proof != nil {
			source = report.Proof.Source
		}
		return emitProof(input, out, req.Files, report, report.Verdict, report.Reason, report.ProofFile, source)
	}
	if err := recheckModel(input, req.Files); err != nil {
		return err
	}
	if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
		return err
	}
	if report.Verdict != verify.Exhaustive {
		return exitStatus(1)
	}
	return nil
}
