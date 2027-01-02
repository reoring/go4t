package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/internal/machinesynth"
)

const interactiveUsage = "go4t synth FILE.gt --interactive [--answer State,Event=Next]... [--json] [-o NEW_DIR]"

type interactiveOptions struct {
	enabled bool
	json    bool
	answers []machinesynth.Answer
}

func (o *interactiveOptions) register(f *flag.FlagSet) {
	f.BoolVar(&o.enabled, "interactive", false, "resolve ambiguous history transitions explicitly")
	f.BoolVar(&o.json, "json", false, "report the next question or checked result without prompting")
	f.Func("answer", "answer a transition question (repeatable)", func(value string) error {
		state, rest, _ := strings.Cut(value, ",")
		event, next, _ := strings.Cut(rest, "=")
		if !validName(state) || !validName(event) || !validName(next) {
			return errors.New("expected --answer State,Event=Next")
		}
		o.answers = append(o.answers, machinesynth.Answer{State: state, Event: event, Next: next})
		return nil
	})
}

// Check presence before native dispatch: even an explicit default belongs to
// its own mode, and neither --json nor --answer opts into a dialogue.
func (o interactiveOptions) validate(f *flag.FlagSet) error {
	var err error
	f.Visit(func(v *flag.Flag) {
		switch v.Name {
		case "interactive", "json", "answer":
			if !o.enabled {
				err = errors.New(interactiveUsage)
			}
		case "o":
			if o.enabled && v.Value.String() == "" {
				err = errors.New(interactiveUsage)
			}
		default:
			if o.enabled {
				err = fmt.Errorf("synth: --%s cannot be combined with --interactive", v.Name)
			}
		}
	})
	return err
}

func (o interactiveOptions) run(input, dir string) error {
	if dir != "" {
		if err := freshOutput("synth", dir); err != nil {
			return err
		}
	}
	source, err := os.ReadFile(input)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var ask func(machinesynth.Question) (string, error)
	if !o.json {
		in := bufio.NewScanner(os.Stdin)
		ask = func(q machinesynth.Question) (string, error) { return askTransition(ctx, in, q) }
	}
	result, err := machinesynth.Interact(ctx, source, o.answers, ask)
	if err != nil {
		return fmt.Errorf("synth %s: %w", input, err)
	}
	var report []byte
	if o.json || dir != "" {
		report, err = abstractJSON(result)
		if err != nil {
			return err
		}
	}
	recheck := func() error {
		current, err := os.ReadFile(input)
		if err != nil {
			return err
		}
		if !bytes.Equal(current, source) {
			return fmt.Errorf("synth: %s changed during synthesis", input)
		}
		return ctx.Err()
	}
	if dir != "" && result.Machine != nil {
		err = publishInteraction(dir, result, report, recheck)
	} else {
		err = recheck()
	}
	if err != nil {
		return err
	}
	if o.json {
		if _, err := os.Stdout.Write(report); err != nil {
			return err
		}
		if result.Pending != nil {
			return exitStatus(1)
		}
		return nil
	}
	if dir == "" {
		if _, err := os.Stdout.Write(result.Requirements); err != nil {
			return err
		}
	}
	fmt.Fprintf(os.Stderr, "%s history machine (decisions: %d)\n", result.Outcome, len(result.Decisions))
	return nil
}

func askTransition(ctx context.Context, in *bufio.Scanner, q machinesynth.Question) (string, error) {
	fmt.Fprintf(os.Stderr, "%d candidates: step(%s, %s) = ?\n", q.Candidates, q.State, q.Event)
	for i, option := range q.Options {
		fmt.Fprintf(os.Stderr, "  %d. %s (%d remaining)\n", i+1, option.Next, option.Remaining)
	}
	ready := make(chan bool, 1)
	for {
		fmt.Fprint(os.Stderr, "Choose a state name or number, or cancel: ")
		// An interrupt must end the CLI even while the terminal read blocks.
		go func() { ready <- in.Scan() }()
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case ok := <-ready:
			if !ok {
				if err := in.Err(); err != nil {
					return "", err
				}
				return "", fmt.Errorf("no answer for %s,%s: %w", q.State, q.Event, io.EOF)
			}
		}
		choice := strings.TrimSpace(in.Text())
		if choice == "cancel" {
			return "", context.Canceled
		}
		for i, option := range q.Options {
			if choice == option.Next || choice == strconv.Itoa(i+1) {
				return option.Next, nil
			}
		}
		fmt.Fprintln(os.Stderr, "Invalid choice.")
	}
}

func publishInteraction(dir string, result *machinesynth.Interaction, report []byte, recheck func() error) error {
	ir, err := json.MarshalIndent(result.Machine.IR, "", "  ")
	if err != nil {
		return err
	}
	return stageReview("synth", dir, func(staging string) error {
		if err := os.Mkdir(filepath.Join(staging, "source"), 0o700); err != nil {
			return err
		}
		for name, data := range map[string][]byte{
			"requirements.gt":   result.Requirements,
			"source/machine.gt": result.Machine.Source,
			"machine.ir.json":   append(ir, '\n'),
			"report.json":       report,
		} {
			if err := driver.WriteNew(filepath.Join(staging, name), data); err != nil {
				return err
			}
		}
		return nil
	}, recheck)
}
