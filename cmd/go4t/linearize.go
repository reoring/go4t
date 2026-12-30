package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify/linear"
)

func runLinearize(f *flag.FlagSet, args []string) error {
	var req verification.LinearRequest
	var history, output string
	f.StringVar(&history, "history", "", "recorded calls in JSON")
	f.StringVar(&output, "emit-evidence", "", "new directory for the decided history report")
	f.StringVar(&req.Shrink, "shrink", "", "prefix: find the first violating response")
	f.IntVar(&req.Configs, "configs", 100000, "maximum configurations across all searches")
	f.DurationVar(&req.Timeout, "timeout", 30*time.Second, "shared execution timeout")
	if err := f.Parse(args); err != nil {
		return fmt.Errorf("linearize: %w", err)
	}
	if f.NArg() != 1 || history == "" {
		return errors.New("linearize: expected one model and --history FILE")
	}
	var invalid string
	f.Visit(func(v *flag.Flag) {
		if v.Value.String() == "" {
			invalid = v.Name
		}
	})
	if invalid != "" {
		return fmt.Errorf("linearize: empty --%s", invalid)
	}
	input := f.Arg(0)
	if output != "" {
		if err := reviewDestination("linearize", input, output); err != nil {
			return err
		}
	}
	var err error
	req.History, err = readLinearHistory(history)
	if err != nil {
		return err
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
	r, err := verification.Linearize(context.Background(), req)
	if err != nil {
		return fmt.Errorf("linearize: %w", err)
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	recheck := func() error {
		current, err := parseFiles([]string{input})
		if err != nil {
			return err
		}
		if digest, err := modelDigest(current); err != nil || digest != req.SourceDigest {
			return errors.New("linearize: model changed during verification")
		}
		if after, err := readLinearHistory(history); err != nil || !bytes.Equal(after, req.History) {
			return errors.New("linearize: history changed during verification")
		}
		return nil
	}
	if output != "" && (r.Outcome == linear.Linearizable || r.Outcome == linear.NonLinearizable) {
		if err := publishReview("linearize", output, map[string][]byte{"evidence.json": data}, recheck); err != nil {
			return err
		}
	} else if err := recheck(); err != nil {
		return err
	}
	if _, err := os.Stdout.Write(data); err != nil {
		return err
	}
	if r.Outcome != linear.Linearizable {
		return exitStatus(1)
	}
	return nil
}

func readLinearHistory(path string) ([]byte, error) {
	const limit = 1 << 20
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("linearize: expected a regular history file of at most 1 MiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, errors.New("linearize: history exceeds 1 MiB")
	}
	return data, nil
}
