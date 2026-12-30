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
	"path/filepath"
	"time"

	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify/linear"
)

func runLinearize(f *flag.FlagSet, args []string) error {
	var req verification.LinearRequest
	var history, output, checkCore string
	f.StringVar(&history, "history", "", "recorded calls in JSON")
	f.StringVar(&output, "emit-evidence", "", "new directory for the decided history report")
	f.StringVar(&checkCore, "check-core", "", "validate a conflict core directory against the same history, model and limits")
	f.StringVar(&req.Shrink, "shrink", "", "prefix: first violating response; core: inclusion-minimal conflicting responses")
	f.IntVar(&req.Configs, "configs", 100000, "maximum configurations across searches and core replays")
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
	if checkCore != "" && (output != "" || req.Shrink != "") {
		return errors.New("linearize: --check-core cannot be combined with --emit-evidence or --shrink")
	}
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
	if checkCore != "" {
		req.Shrink = "core"
		req.CheckCore, err = readLinearCore(checkCore, req.Configs)
		if err != nil {
			return err
		}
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
		if checkCore != "" {
			if after, err := readLinearCore(checkCore, req.Configs); err != nil || !bytes.Equal(after, req.CheckCore) {
				return errors.New("linearize: core evidence changed during verification")
			}
		}
		return nil
	}
	publish := r.Outcome == linear.Linearizable || r.Outcome == linear.NonLinearizable
	if req.Shrink == "core" {
		publish = r.Core != nil && r.Core.Minimal
	}
	if output != "" && publish {
		if err := publishReview("linearize", output, map[string][]byte{"evidence.json": data}, recheck); err != nil {
			return err
		}
	} else if err := recheck(); err != nil {
		return err
	}
	if _, err := os.Stdout.Write(data); err != nil {
		return err
	}
	// A successful recheck certifies only the supplied conflict evidence.
	// A fresh NON_LINEARIZABLE result still exits 1.
	if !r.CoreChecked && r.Outcome != linear.Linearizable {
		return exitStatus(1)
	}
	return nil
}

func readLinearHistory(path string) ([]byte, error) {
	return readLinearFile(path, "history", 1<<20, "1 MiB")
}

func readLinearCore(dir string, configs int) ([]byte, error) {
	dir = filepath.Clean(dir)
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return nil, errors.New("linearize: expected a core evidence directory")
	}
	// Each replayed ID costs one configuration and at most 21 bytes of
	// compact JSON. At most 4096 orders of 4096 calls can ever be legal.
	limit := 1<<20 + 21*min(max(configs, 0), 4096*4096)
	return readLinearFile(filepath.Join(dir, "evidence.json"), "core evidence", int64(limit), fmt.Sprintf("%d bytes", limit))
}

func readLinearFile(path, kind string, limit int64, size string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("linearize: expected a regular %s file of at most %s", kind, size)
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
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("linearize: %s exceeds %s", kind, size)
	}
	return data, nil
}
