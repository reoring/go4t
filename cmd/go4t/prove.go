package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/reoring/go4t/internal/induction"
	"github.com/reoring/go4t/internal/population"
	"github.com/reoring/go4t/verify"
	engine "github.com/reoring/go4t/verify/induction"
)

func runProve(flags *flag.FlagSet, args []string) error {
	var req induction.Request
	var sym symbolicOptions
	sym.register(flags)
	var pop populationOptions
	pop.register(flags, false)
	flags.StringVar(&req.Target, "invariant", "safe", "public State predicate")
	flags.Func("composition", "named composition plan", func(name string) error {
		if req.Composition != "" || !validName(name) {
			return errors.New("expected one composition name")
		}
		req.Composition = name
		return nil
	})
	flags.Func("candidate", "auxiliary State predicate (repeatable)", func(name string) error {
		if !validName(name) {
			return errors.New("expected a predicate name")
		}
		req.Candidates = append(req.Candidates, name)
		return nil
	})
	flags.Func("strengthen", "add implication candidates", func(value string) error {
		if value != "auto" {
			return errors.New("expected --strengthen auto")
		}
		req.Automatic = true
		return nil
	})
	flags.Uint64Var(&req.Limits.Pairs, "pairs", engine.MaxPairs, "diagnostic state/event budget")
	flags.IntVar(&req.Limits.States, "states", 100000, "maximum reachable states")
	flags.DurationVar(&req.Limits.Timeout, "timeout", 30*time.Second, "diagnostic execution deadline")
	out := flags.String("emit-proof", "", "fresh directory for a checked package")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("prove: %w", err)
	}
	if flags.NArg() != 1 || !validName(req.Target) {
		return errors.New(usage)
	}
	if req.Limits.States < 1 || req.Limits.Pairs < 1 || req.Limits.Pairs > engine.MaxPairs || req.Limits.Timeout <= 0 {
		return fmt.Errorf("prove: expected positive limits and at most %d pairs", engine.MaxPairs)
	}
	input := flags.Arg(0)
	if err := sym.validate(flags); err != nil {
		return fmt.Errorf("prove: %w", err)
	}
	if sym.enabled {
		sym.request.Target = req.Target
		sym.request.Limits.States = req.Limits.States
		sym.request.Limits.Timeout = req.Limits.Timeout
		return sym.run(input, *out)
	}
	if pop.name != "" {
		if err := pop.validate(flags); err != nil {
			return err
		}
		return runPopulation(input, population.Request{Name: pop.name, Candidates: req.Candidates, Automatic: req.Automatic,
			Pairs: req.Limits.Pairs, States: req.Limits.States, Timeout: req.Limits.Timeout}, nil, "", *out)
	}
	var err error
	req.Files, err = modelFiles(input)
	if err != nil {
		return err
	}
	if *out != "" {
		if err := reviewDestination("prove", input, *out); err != nil {
			return err
		}
	}
	req.Tool, err = bindingBinaryIdentity()
	if err != nil {
		return err
	}
	report, err := induction.Prove(context.Background(), req)
	if err != nil {
		return diagnostic(input, err)
	}
	return emitProof(input, *out, req.Files, report, report.Verdict, report.Reason, report.ProofFile, report.Proof.Source)
}

func recheckModel(input string, files map[string][]byte) error {
	current, err := modelFiles(input)
	if err != nil {
		return err
	}
	if !maps.EqualFunc(files, current, bytes.Equal) {
		return errors.New("model changed during verification")
	}
	return nil
}

func emitProof(input, out string, files map[string][]byte, report any, verdict verify.Verdict, reason, proofFile string, source []byte) error {
	data, err := json.Marshal(report)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if verdict == verify.Proved {
		recheck := func() error { return recheckModel(input, files) }
		if out == "" {
			err = recheck()
		} else {
			bundle := maps.Clone(files)
			bundle[proofFile] = source
			bundle["evidence.json"] = data
			err = publishReview("prove", out, bundle, recheck)
		}
		if err != nil {
			return err
		}
	}
	if _, err := os.Stdout.Write(data); err != nil {
		return err
	}
	if verdict != verify.Proved {
		fmt.Fprintf(os.Stderr, "%s: %s: %s\n", input, verdict, reason)
		return exitStatus(1)
	}
	return nil
}

// Read exactly the package that can be copied into the proof bundle. Module
// imports and the prelude are resolved by the isolated induction loader.
func modelFiles(input string) (map[string][]byte, error) {
	info, err := os.Stat(input)
	if err != nil {
		return nil, err
	}
	paths := []string{input}
	if info.IsDir() {
		entries, err := os.ReadDir(input)
		if err != nil {
			return nil, err
		}
		paths = nil
		for _, ent := range entries {
			if !ent.IsDir() && filepath.Ext(ent.Name()) == ".gt" {
				paths = append(paths, filepath.Join(input, ent.Name()))
			}
		}
	}
	files := make(map[string][]byte, len(paths))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		files[filepath.Base(path)] = data
	}
	return files, nil
}

// Resolve the nearest existing ancestor before creating anything. A symlink
// to the input directory must not turn an external output into a nested one.
func reviewDestination(command, input, output string) error {
	if err := freshOutput(command, output); err != nil {
		return err
	}
	base, err := filepath.EvalSymlinks(input)
	if err != nil {
		return err
	}
	base, err = filepath.Abs(base)
	if err != nil {
		return err
	}
	parent, err := filepath.Abs(filepath.Dir(output))
	if err != nil {
		return err
	}
	for {
		resolved, err := filepath.EvalSymlinks(parent)
		if err == nil {
			rel, err := filepath.Rel(base, resolved)
			if err != nil {
				return err
			}
			if filepath.IsLocal(rel) {
				return fmt.Errorf("%s: output must be outside the model directory", command)
			}
			return nil
		}
		if !os.IsNotExist(err) || filepath.Dir(parent) == parent {
			return err
		}
		parent = filepath.Dir(parent)
	}
}
