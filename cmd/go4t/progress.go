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
	"github.com/reoring/go4t/verify/temporal"
)

type progressOptions struct {
	name, mode       string
	abstraction, pin string
	suggest          bool
	edges            int
}

func (o *progressOptions) register(f *flag.FlagSet) {
	f.StringVar(&o.abstraction, "using-abstraction", "", "checked review for this progress property")
	f.StringVar(&o.pin, "abstraction-pin", "", "trusted SHA-256 of the abstraction evidence")
	f.Func("progress", "named temporal response property", func(s string) error {
		if o.name != "" || !validName(s) {
			return errors.New("expected one progress name")
		}
		o.name = s
		return nil
	})
	f.Func("fairness", "none (default) or declared", func(s string) error {
		if o.mode != "" || s != "none" && s != "declared" {
			return errors.New("expected --fairness none or declared once")
		}
		o.mode = s
		return nil
	})
	f.BoolVar(&o.suggest, "suggest-fairness", false, "find sufficient fairness without changing the requested verdict")
	f.IntVar(&o.edges, "edges", 2000000, "maximum progress or conformance graph transitions (0 for unlimited)")
}

func (o progressOptions) validateAbstraction(f *flag.FlagSet) error {
	var err error
	f.Visit(func(v *flag.Flag) {
		switch v.Name {
		case "using-abstraction":
			if o.abstraction == "" || o.name == "" {
				err = errors.New("--using-abstraction requires --progress and a review directory")
			}
		case "abstraction-pin":
			if o.pin == "" || o.abstraction == "" {
				err = errors.New("--abstraction-pin requires --using-abstraction and a digest")
			}
		case "replay":
			if o.abstraction != "" {
				err = errors.New("replay the lifted counterexample on the original model without --using-abstraction")
			}
		}
	})
	return err
}

func (o *progressOptions) validate(f *flag.FlagSet) error {
	var err error
	f.Visit(func(v *flag.Flag) {
		switch v.Name {
		case "edges", "fairness", "suggest-fairness":
			if o.name == "" {
				err = fmt.Errorf("--%s requires --progress", v.Name)
			}
		case "population", "size", "symmetry", "invariant", "save-test":
			if o.name != "" {
				err = fmt.Errorf("--%s cannot be combined with --progress", v.Name)
			}
		case "replay":
			if o.name != "" && (o.suggest || v.Value.String() == "") {
				err = errors.New("progress replay requires a report and cannot suggest fairness")
			}
		}
	})
	if o.edges < 0 {
		return errors.New("negative progress edge bound")
	}
	if o.mode == "" {
		o.mode = "none"
	}
	return err
}

func (o progressOptions) run(input string, limits verify.Limits, replay string, contracts contractOptions) error {
	in, tool, err := contracts.load(o.name, "explore")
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
	program, err := checkFiles(files, false)
	if err != nil {
		return err
	}
	req := verification.ProgressRequest{Modules: files, Program: program, Name: o.name, Mode: o.mode, Tool: tool, SourceDigest: digest, Contract: in,
		Options: temporal.Options{States: limits.States, Depth: limits.Depth, Edges: o.edges, Timeout: limits.Timeout, Suggest: o.suggest}}
	if replay != "" {
		req.Replay, err = os.ReadFile(replay)
		if err != nil {
			return err
		}
		if len(req.Replay) == 0 {
			return errors.New("empty temporal replay")
		}
	}
	var r verification.ProgressReport
	if o.abstraction == "" {
		r, err = verification.Progress(context.Background(), req)
	} else {
		r, err = o.progressUsing(req)
	}
	if err != nil {
		return err
	}
	if in != nil {
		if err := contracts.recheck(in, "explore"); err != nil {
			return err
		}
	}
	current, err := parseFiles([]string{input})
	if err != nil {
		return err
	}
	if after, err := modelDigest(current); err != nil || after != digest {
		return errors.New("explore: progress model changed during verification")
	}
	if err := json.NewEncoder(os.Stdout).Encode(r); err != nil {
		return err
	}
	if r.Verdict != verify.Exhaustive || in != nil && (r.Contract == nil || r.Contract.Gate != contract.Ready) {
		return exitStatus(1)
	}
	return nil
}
