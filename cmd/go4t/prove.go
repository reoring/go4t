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
	"github.com/reoring/go4t/verify"
	engine "github.com/reoring/go4t/verify/induction"
)

func runProve(flags *flag.FlagSet, args []string) error {
	var req induction.Request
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
	var err error
	req.Files, err = modelFiles(input)
	if err != nil {
		return err
	}
	if *out != "" {
		if err := proofDestination(input, *out); err != nil {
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
	data, err := json.Marshal(report)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if report.Verdict == verify.Proved {
		recheck := func() error {
			current, err := modelFiles(input)
			if err != nil {
				return err
			}
			if !maps.EqualFunc(req.Files, current, bytes.Equal) {
				return errors.New("prove: model changed during verification")
			}
			return nil
		}
		if *out == "" {
			err = recheck()
		} else {
			bundle := maps.Clone(req.Files)
			bundle[report.ProofFile] = report.Proof.Source
			bundle["evidence.json"] = data
			err = publishReview("prove", *out, bundle, recheck)
		}
		if err != nil {
			return err
		}
	}
	if _, err := os.Stdout.Write(data); err != nil {
		return err
	}
	if report.Verdict != verify.Proved {
		fmt.Fprintf(os.Stderr, "%s: %s: %s\n", input, report.Verdict, report.Reason)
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
func proofDestination(input, output string) error {
	if err := freshOutput("prove", output); err != nil {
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
				return errors.New("prove: output must be outside the model directory")
			}
			return nil
		}
		if !os.IsNotExist(err) || filepath.Dir(parent) == parent {
			return err
		}
		parent = filepath.Dir(parent)
	}
}
