package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/reoring/go4t/internal/machinesynth"
)

const incrementalUsage = "go4t synth --incremental [--json] [-o NEW_DIR] (FILE.gt... | -)"

func runIncremental(flags *flag.FlagSet, dir string, jsonOutput bool) error {
	var invalid error
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "incremental", "json":
		case "o":
			if dir == "" {
				invalid = errors.New(incrementalUsage)
			}
		default:
			invalid = fmt.Errorf("synth: --%s cannot be combined with --incremental", f.Name)
		}
	})
	if invalid != nil {
		return invalid
	}
	paths := flags.Args()
	if len(paths) == 0 {
		return errors.New(incrementalUsage)
	}
	for _, path := range paths {
		if strings.HasPrefix(path, "-") && !(path == "-" && len(paths) == 1) {
			return errors.New(incrementalUsage)
		}
	}
	if dir != "" {
		if err := freshOutput("synth", dir); err != nil {
			return err
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return synthesizeRevisions(ctx, paths, os.Stdin, os.Stdout, dir, jsonOutput)
}

func synthesizeRevisions(ctx context.Context, paths []string, in io.Reader, out io.Writer, dir string, jsonOutput bool) error {
	next := func() (string, error) {
		if len(paths) == 0 {
			return "", io.EOF
		}
		path := paths[0]
		paths = paths[1:]
		return path, nil
	}
	if len(paths) == 1 && paths[0] == "-" {
		next = synthesisLines(ctx, in)
	}

	// A path may be edited and submitted again. Only the bytes consumed by
	// the last Update can accompany its machine in a review after EOF.
	var session machinesynth.Session
	var last *machinesynth.Revision
	var input string
	var source, report []byte
	for {
		path, err := next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("synth: reading revision paths: %w", err)
		}
		if strings.TrimSpace(path) == "" {
			return errors.New("synth: empty revision path")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		input = path
		source, err = os.ReadFile(input)
		if err != nil {
			return err
		}
		last, err = session.Update(ctx, source)
		if err != nil {
			return fmt.Errorf("synth %s: %w", input, err)
		}
		if jsonOutput {
			report, err = abstractJSON(last)
			if err != nil {
				return err
			}
			_, err = out.Write(report)
		} else {
			_, err = fmt.Fprintf(out, "%s input=%s previous=%s tables=%d reach_pass=%d solutions=%d reuse=%s reason=%s rechecked=%d reused=%d\n",
				last.Outcome, last.InputSHA256, last.PreviousSHA256, last.Search.Tables, last.Search.ReachPass, last.Search.Solutions,
				last.Reuse.Mode, last.Reuse.Reason, last.Reuse.Rechecked, last.Reuse.Reused)
		}
		if err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if last == nil {
		return errors.New("synth: expected at least one revision path")
	}
	if last.Machine == nil {
		return exitStatus(1)
	}
	if dir == "" {
		return nil
	}
	if !jsonOutput {
		var err error
		report, err = abstractJSON(last)
		if err != nil {
			return err
		}
	}
	return publishHistoryReview(dir, source, last.Machine, report, historyRecheck(ctx, input, source))
}
