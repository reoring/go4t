package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify"
	c "github.com/reoring/go4t/verify/conformance"
)

type traceOptions struct {
	name, output, coverage string
	steps                  int
}

func (o *traceOptions) register(flags *flag.FlagSet) {
	flags.Func("conformance", "named trace projection", func(s string) error {
		if o.name != "" || !validName(s) {
			return errors.New("expected one conformance plan name")
		}
		o.name = s
		return nil
	})
	flags.Func("emit-traces", "new directory for the suite and evidence", func(s string) error {
		if s == "" || o.output != "" {
			return errors.New("expected one nonempty trace destination")
		}
		o.output = s
		return nil
	})
	flags.StringVar(&o.coverage, "coverage", "transitions", "model coverage: transitions")
	flags.IntVar(&o.steps, "steps", 2000000, "maximum total trace steps (0 for unlimited)")
}

func (o traceOptions) validate(flags *flag.FlagSet) error {
	var err error
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "coverage", "emit-traces", "steps":
			if o.name == "" {
				err = fmt.Errorf("--%s requires --conformance", f.Name)
			}
		case "replay", "progress", "fairness", "suggest-fairness", "population", "size", "symmetry", "save-test", "invariant":
			if o.name != "" {
				err = fmt.Errorf("--%s cannot be combined with --conformance", f.Name)
			}
		}
	})
	if err != nil {
		return err
	}
	if o.name != "" && (o.output == "" || o.steps < 0 || o.coverage != "transitions") {
		return errors.New("conformance requires --emit-traces NEW_DIR, transitions coverage and nonnegative step budget")
	}
	return nil
}

func (o traceOptions) run(input string, bounds verify.Limits, edges int, options contractOptions) error {
	if edges < 0 {
		return errors.New("negative conformance edge bound")
	}
	if err := reviewDestination("explore", input, o.output); err != nil {
		return err
	}
	in, tool, err := options.load(o.name, "explore")
	if err != nil {
		return err
	}
	if in == nil {
		tool, err = bindingBinaryIdentity()
		if err != nil {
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
	prog, err := checkFiles(files, false)
	if err != nil {
		return err
	}
	req := verification.ConformanceRequest{Modules: files, Program: prog, Name: o.name, Tool: tool, SourceDigest: digest, Contract: in,
		Limits: c.Limits{States: bounds.States, Depth: bounds.Depth, Timeout: bounds.Timeout, Edges: edges, Steps: o.steps}}
	r, suite, err := verification.Conformance(context.Background(), req)
	if err != nil {
		return err
	}
	recheck := func() error {
		if in != nil {
			if err := options.recheck(in, "explore"); err != nil {
				return err
			}
		}
		current, err := parseFiles([]string{input})
		if err != nil {
			return err
		}
		if after, err := modelDigest(current); err != nil || after != digest {
			return errors.New("explore: conformance model changed during generation")
		}
		return nil
	}
	report, err := json.Marshal(r)
	if err != nil {
		return err
	}
	report = append(report, '\n')
	if r.Verdict == verify.Exhaustive {
		if suite == nil || r.Counts == nil || *r.Counts != suite.Counts || r.Digest != suite.Digest || r.Identity != suite.Identity {
			return errors.New("explore: missing or mismatched trace suite")
		}
		data, err := json.Marshal(suite)
		if err != nil {
			return err
		}
		if err := publishReview("explore", o.output, map[string][]byte{"suite.json": append(data, '\n'), "evidence.json": report}, recheck); err != nil {
			return err
		}
	} else if err := recheck(); err != nil {
		return err
	}
	if _, err := os.Stdout.Write(report); err != nil {
		return err
	}
	if r.Verdict != verify.Exhaustive || in != nil && (r.Contract == nil || r.Contract.Gate != contract.Ready) {
		return exitStatus(1)
	}
	return nil
}
