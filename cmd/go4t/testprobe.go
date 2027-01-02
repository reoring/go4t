package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/reoring/go4t/internal/testprobe"
)

const probeUsage = "go4t observe DIR [--timeout DURATION] | go4t amplify DIR --plan FILE [--timeout DURATION]"

func runProbe(name string, args []string) error {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	budget := flags.Duration("timeout", 2*time.Minute, "total build and test timeout")
	var file string
	if name == "amplify" {
		flags.StringVar(&file, "plan", "", "trusted test plan")
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		args = append(slices.Clip(args[1:]), args[0])
	}
	if err := flags.Parse(args); err != nil || flags.NArg() != 1 || flags.Arg(0) == "" || *budget <= 0 || (name == "amplify" && file == "") {
		return errors.New(probeUsage)
	}
	var plan []byte
	if file != "" {
		var err error
		plan, err = os.ReadFile(file)
		if err != nil {
			return err
		}
		if len(plan) == 0 {
			return errors.New("amplify: empty plan")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), *budget)
	defer cancel()
	report, err := testprobe.Execute(ctx, flags.Arg(0), plan)
	if ctx.Err() != nil {
		return fmt.Errorf("%s: %w", name, ctx.Err())
	}
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
		return err
	}
	if report.Verdict != "TESTED" {
		return exitStatus(1)
	}
	return nil
}
