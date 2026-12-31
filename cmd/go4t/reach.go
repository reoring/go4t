package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify"
)

func runReach(f *flag.FlagSet, input, name, output string, limits verify.Limits) error {
	return runReachMode(f, input, name, output, "", limits, false)
}

func runVacuity(f *flag.FlagSet, input, name, output, invariant string, limits verify.Limits, sensitivity bool) error {
	if !validName(invariant) {
		return errors.New("explore: expected --invariant NAME")
	}
	return runReachMode(f, input, name, output, invariant, limits, sensitivity)
}

func runReachMode(f *flag.FlagSet, input, name, output, invariant string, limits verify.Limits, sensitivity bool) error {
	var err error
	f.Visit(func(v *flag.Flag) {
		switch v.Name {
		case "reach", "states", "depth", "timeout":
		case "emit-evidence":
			if output == "" {
				err = errors.New("explore: expected --emit-evidence NEW_DIR")
			}
		case "analyze-vacuity", "sensitivity", "invariant":
			if invariant != "" {
				return
			}
			fallthrough
		default:
			err = fmt.Errorf("explore: --%s cannot be combined with --reach", v.Name)
		}
	})
	if err != nil {
		return err
	}
	if output != "" {
		if err := reviewDestination("explore", input, output); err != nil {
			return err
		}
	}
	files, err := parseFiles([]string{input})
	if err != nil {
		return err
	}
	digest, err := modelDigest(files)
	if err != nil {
		return err
	}
	program, err := checkFiles(files, false)
	if err != nil {
		return err
	}
	tool, err := bindingBinaryIdentity()
	if err != nil {
		return err
	}
	req := verification.ReachRequest{
		Modules: files, Program: program, Name: name, SourceDigest: digest, Tool: tool, Limits: limits,
	}
	var result interface{ Success() bool }
	var traversal verify.Verdict
	if invariant == "" {
		r, err := verification.Reach(context.Background(), req)
		if err != nil {
			return fmt.Errorf("explore: %w", err)
		}
		result, traversal = &r, r.Traversal
	} else {
		r, err := verification.AnalyzeVacuity(context.Background(), req, invariant, sensitivity)
		if err != nil {
			return fmt.Errorf("explore: %w", err)
		}
		result, traversal = &r, r.Traversal
	}
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	recheck := func() error {
		current, err := parseFiles([]string{input})
		if err != nil {
			return err
		}
		if after, err := modelDigest(current); err != nil || after != digest {
			return errors.New("explore: reach model changed during verification")
		}
		return nil
	}
	// A closed graph can refute a site just as conclusively as it can
	// satisfy it. Do not publish an interrupted traversal as a review.
	if output != "" && traversal == verify.Exhaustive {
		if err := publishReview("explore", output, map[string][]byte{"evidence.json": data}, recheck); err != nil {
			return err
		}
	} else if err := recheck(); err != nil {
		return err
	}
	if _, err := os.Stdout.Write(data); err != nil {
		return err
	}
	if !result.Success() {
		return exitStatus(1)
	}
	return nil
}
