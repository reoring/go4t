package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	"github.com/reoring/go4t/internal/scalarbundle"
	"github.com/reoring/go4t/internal/scalarsynth"
	"github.com/reoring/go4t/internal/synth"
	"github.com/reoring/go4t/parser"
)

const scalarUsage = "go4t synth FILE.gt (--bundle NEW_DIR [--depth 0..3] | --check-bundle DIR)"

type scalarOptions struct {
	dir      string
	check    bool
	depth    int
	depthSet bool
}

func (o *scalarOptions) register(f *flag.FlagSet) {
	o.depth = scalarsynth.MaxDepth
	destination := func(check bool) func(string) error {
		return func(dir string) error {
			if dir == "" || o.dir != "" {
				return errors.New("expected exactly one nonempty bundle directory")
			}
			o.dir, o.check = dir, check
			return nil
		}
	}
	f.Func("bundle", "new scalar bundle directory", destination(false))
	f.Func("check-bundle", "recheck an existing scalar bundle", destination(true))
	f.Func("depth", "maximum scalar branch depth", func(value string) error {
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > scalarsynth.MaxDepth || o.depthSet {
			return fmt.Errorf("expected one --depth in 0..%d", scalarsynth.MaxDepth)
		}
		o.depth, o.depthSet = n, true
		return nil
	})
}

func (o scalarOptions) run(flags *flag.FlagSet, input string) error {
	allowed := 1
	if o.depthSet && !o.check {
		allowed++
	}
	if o.dir == "" || flags.NFlag() != allowed {
		return errors.New(scalarUsage)
	}
	if !o.check {
		if err := freshOutput("synth", o.dir); err != nil {
			return err
		}
	}
	data, err := os.ReadFile(input)
	if err != nil {
		return err
	}
	f, err := parser.ParseSynth(string(data))
	if err != nil {
		return diagnostic(input, err)
	}
	f.Name = input
	in, err := synth.CheckInput(f)
	if err != nil {
		return diagnostic(input, err)
	}
	name := in.Target.Name
	unchanged := func() error {
		now, err := os.ReadFile(input)
		if err != nil {
			return err
		}
		if !bytes.Equal(data, now) {
			return errors.New("synth: input changed during verification")
		}
		return nil
	}
	ctx := context.Background()
	tools, err := scalarTools(ctx)
	if err != nil {
		return err
	}
	if o.check {
		files, err := readScalarFiles(o.dir, name)
		if err != nil {
			return err
		}
		receipt, err := scalarbundle.Recheck(ctx, in, files, tools)
		if err != nil {
			return fmt.Errorf("synth: rechecking %s: %w", o.dir, err)
		}
		if err := unchanged(); err != nil {
			return err
		}
		_, err = os.Stdout.Write(receipt)
		return err
	}
	files, err := scalarbundle.Generate(ctx, in, o.depth, tools)
	if err != nil {
		return diagnostic(input, err)
	}
	if err := publishScalarFiles(o.dir, name, files, unchanged); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "SYNTHESIZED %s (scalar bundle)\n", name)
	return nil
}

func scalarTools(ctx context.Context) (scalarbundle.Tools, error) {
	id, err := bindingBinaryIdentity()
	if err != nil {
		return scalarbundle.Tools{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, scalarsynth.QueryTimeout)
	defer cancel()
	version, err := exec.CommandContext(ctx, "z3", "-version").Output()
	if err != nil {
		return scalarbundle.Tools{}, fmt.Errorf("synth: UNKNOWN: Z3 version: %w", err)
	}
	z3 := strings.TrimSpace(string(version))
	if z3 == "" {
		return scalarbundle.Tools{}, errors.New("synth: UNKNOWN: missing Z3 version")
	}
	return scalarbundle.Tools{Compiler: id, Go: runtime.Version(), Z3: z3}, nil
}
