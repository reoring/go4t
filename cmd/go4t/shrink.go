package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify"
)

type shrinkEvidence struct {
	verification.ShrinkReport
	Tool          string `json:"tool"`
	SourceDigest  string `json:"source_sha256"`
	InputDigest   string `json:"input_sha256"`
	WitnessDigest string `json:"witness_sha256,omitempty"`
	Budget        int    `json:"budget"`
	Timeout       string `json:"timeout"`
}

func runShrink(f *flag.FlagSet, args []string) error {
	progress := registerProgressReduction(f)
	witness := f.String("witness", "", "counterexample report file")
	invariant := f.String("invariant", "safe", "go4t invariant")
	budget := f.Int("budget", 10000, "maximum probes including original and confirmation")
	timeout := f.Duration("timeout", 30*time.Second, "reduction timeout")
	output := f.String("emit-witness", "", "new witness directory")
	if err := f.Parse(args); err != nil {
		return fmt.Errorf("shrink: %w", err)
	}
	if f.NArg() != 1 || !validName(*invariant) || *witness == "" {
		return errors.New(usage)
	}
	if *budget < 1 || *timeout <= 0 {
		return errors.New("shrink: expected positive budget and timeout")
	}
	input := f.Arg(0)
	if *output != "" {
		if err := reviewDestination("shrink", input, *output); err != nil {
			return err
		}
	}
	data, err := os.ReadFile(*witness)
	if err != nil {
		return err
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
	recheck := func() error {
		current, err := parseFiles([]string{input})
		if err != nil {
			return err
		}
		if after, err := modelDigest(current); err != nil || after != digest {
			return errors.New("shrink: model changed during reduction")
		}
		if after, err := os.ReadFile(*witness); err != nil || !bytes.Equal(after, data) {
			return errors.New("shrink: witness changed during reduction")
		}
		return nil
	}
	if progress.selected(f) {
		req := verification.ProgressRequest{Modules: files, Program: program, Tool: tool, SourceDigest: digest, Replay: data}
		return progress.run(f, req, *output, *budget, *timeout, recheck)
	}
	// A raw explore report supplies only a path, not a reusable subject or
	// failure ID. Never strip a contract, comparison inputs or other evidence.
	var raw struct {
		Verdict verify.Verdict `json:"verdict"`
		Checked uint64         `json:"checked"`
		Events  []string       `json:"events"`
	}
	if err := contract.DecodeStrict(data, &raw); err != nil {
		return fmt.Errorf("shrink: expected an uncontracted explore report: %w", err)
	}
	if raw.Verdict != verify.Counterexample || raw.Checked == 0 || len(raw.Events) == 0 && raw.Checked != 1 {
		return errors.New("shrink: expected an explore COUNTEREXAMPLE report")
	}
	r, err := verification.Shrink(context.Background(), verification.ShrinkRequest{
		Program: program, Invariant: *invariant, Tool: tool, SourceDigest: digest,
		Events: raw.Events, Budget: *budget, Timeout: *timeout,
	})
	if err != nil {
		return err
	}
	evidence := shrinkEvidence{ShrinkReport: r, Tool: tool, SourceDigest: digest,
		InputDigest: abstractSHA(data), Budget: *budget, Timeout: timeout.String()}
	var reduced []byte
	if r.ShrinkWitness != nil {
		reduced, err = abstractJSON(verify.Report{Verdict: r.Verdict, Events: r.Events, Checked: r.Checked})
		if err != nil {
			return err
		}
		evidence.WitnessDigest = abstractSHA(reduced)
	}
	report, err := abstractJSON(evidence)
	if err != nil {
		return err
	}
	if reduced != nil && *output != "" {
		if err := publishReview("shrink", *output, map[string][]byte{"witness.json": reduced, "evidence.json": report}, recheck); err != nil {
			return err
		}
	} else if err := recheck(); err != nil {
		return err
	}
	if _, err := os.Stdout.Write(report); err != nil {
		return err
	}
	if reduced == nil {
		return exitStatus(1)
	}
	return nil
}
