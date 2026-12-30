package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
)

// Do not allow a second selector, seed or destination to silently replace
// the first. Keep the flag package's normal value and Boolean parsing.
type propertyFlag struct {
	flag.Value
	seen bool
}

func (v *propertyFlag) Set(s string) error {
	if v.seen {
		return errors.New("option specified more than once")
	}
	v.seen = true
	return v.Value.Set(s)
}

func (v *propertyFlag) IsBoolFlag() bool {
	b, ok := v.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

func runProperty(f *flag.FlagSet, args []string) error {
	var req verification.PropertyRequest
	f.StringVar(&req.Name, "property", "", "declared Bool predicate")
	f.Int64Var(&req.Seed, "seed", 0x674f3474, "signed generator seed")
	f.IntVar(&req.Trials, "trials", 100, "number of generated inputs")
	f.DurationVar(&req.Timeout, "timeout", 30*time.Second, "execution timeout")
	shrink := f.Bool("shrink", false, "reduce a failing input")
	output := f.String("emit-witness", "", "new directory for a failing input")
	replay := f.String("replay", "", "reproduce a saved property failure")
	f.VisitAll(func(v *flag.Flag) { v.Value = &propertyFlag{Value: v.Value} })
	if err := f.Parse(args); err != nil {
		return fmt.Errorf("test: %w", err)
	}
	var invalid string
	f.Visit(func(v *flag.Flag) {
		if strings.TrimSpace(v.Value.String()) == "" {
			invalid = v.Name
		}
	})
	switch {
	case invalid != "":
		return fmt.Errorf("test: empty --%s", invalid)
	case f.NArg() != 1:
		return errors.New("test: expected one property model")
	case *replay != "" && f.NFlag() != 1:
		return errors.New("test: --replay DIR cannot be combined with property campaign flags")
	case *replay == "" && !validName(req.Name):
		return errors.New("test: expected --property NAME or --replay DIR")
	case req.Trials < 1 || req.Trials > verification.MaxPropertyTrials || req.Timeout <= 0:
		return fmt.Errorf("test: expected --trials in 1..%d and a positive --timeout", verification.MaxPropertyTrials)
	}
	if *shrink {
		req.ShrinkBudget = verification.PropertyShrinkBudget
	}
	input := f.Arg(0)
	if *output != "" {
		if err := reviewDestination("test", input, *output); err != nil {
			return err
		}
	}
	var original []byte
	if *replay != "" {
		var err error
		original, err = readPropertyWitness(*replay)
		if err != nil {
			return err
		}
		var saved propertyEvidence
		if err := contract.DecodeStrict(original, &saved); err != nil {
			return fmt.Errorf("test: invalid property witness: %w", err)
		}
		canonical, err := propertyJSON(saved.PropertyReport)
		if err != nil || !bytes.Equal(canonical, original) {
			return fmt.Errorf("test: %w: incomplete or altered property witness", decision.ErrDrift)
		}
		req.Replay = &saved.PropertyReport
		req.PropertyOptions = saved.PropertyOptions
	}
	files, err := parseFiles([]string{input})
	if err != nil {
		return err
	}
	req.SourceDigest, err = modelDigest(files)
	if err != nil {
		return err
	}
	req.Program, err = checkFiles(files, false)
	if err != nil {
		return err
	}
	req.Tool, err = bindingBinaryIdentity()
	if err != nil {
		return err
	}
	r, err := verification.CheckProperty(context.Background(), req)
	if err != nil {
		return fmt.Errorf("test: property %q: %w", req.Name, err)
	}
	data, err := propertyJSON(r)
	if err != nil {
		return err
	}
	recheck := func() error {
		current, err := parseFiles([]string{input})
		if err != nil {
			return err
		}
		if after, err := modelDigest(current); err != nil || after != req.SourceDigest {
			return errors.New("test: property model changed during execution")
		}
		if *replay != "" {
			if after, err := readPropertyWitness(*replay); err != nil || !bytes.Equal(after, original) {
				return errors.New("test: property witness changed during replay")
			}
		}
		return nil
	}
	if *output != "" && r.Verdict == verify.Counterexample {
		if len(data) > maxPropertyWitness {
			return errors.New("test: property witness exceeds 8 MiB")
		}
		if err := publishReview("test", *output, map[string][]byte{"witness.json": data}, recheck); err != nil {
			return err
		}
	} else if err := recheck(); err != nil {
		return err
	}
	if _, err := os.Stdout.Write(data); err != nil {
		return err
	}
	// This is a test exit, never a successful proof verdict.
	if r.Verdict != verify.Tested {
		return exitStatus(1)
	}
	return nil
}

type propertyEvidence struct {
	verification.PropertyReport
	Digest string `json:"witness_sha256"`
}

// Bind the campaign metadata as well as the exact choices. Replaying only
// checks one concrete input; it does not regenerate the original campaign.
func propertyJSON(r verification.PropertyReport) ([]byte, error) {
	data, err := abstractJSON(r)
	if err != nil || r.Replay || r.Verdict != verify.Counterexample {
		return data, err
	}
	return abstractJSON(propertyEvidence{PropertyReport: r, Digest: abstractSHA(data)})
}

const maxPropertyWitness = 8 << 20

func readPropertyWitness(dir string) ([]byte, error) {
	dir = filepath.Clean(dir)
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return nil, errors.New("test: --replay expects a property witness directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "witness.json" {
		return nil, errors.New("test: expected only witness.json in property witness directory")
	}
	info, err := entries[0].Info()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxPropertyWitness {
		return nil, errors.New("test: expected a regular witness.json of at most 8 MiB")
	}
	return os.ReadFile(filepath.Join(dir, "witness.json"))
}
