package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/reoring/go4t/internal/machinesynth"
)

const diffUsage = "go4t diff --before OLD.gt --after NEW.gt [--json]"

func runDiff(flags *flag.FlagSet, args []string) error {
	var before, after string
	path := func(dst *string) func(string) error {
		return func(value string) error {
			if value == "" || *dst != "" {
				return errors.New("expected a single nonempty file path")
			}
			*dst = value
			return nil
		}
	}
	flags.Func("before", "original history requirements", path(&before))
	flags.Func("after", "new history requirements", path(&after))
	jsonOutput := flags.Bool("json", false, "emit a machine-readable comparison")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("diff: %w", err)
	}
	if before == "" || after == "" || flags.NArg() != 0 {
		return errors.New(diffUsage)
	}
	left, err := os.ReadFile(before)
	if err != nil {
		return err
	}
	right, err := os.ReadFile(after)
	if err != nil {
		return err
	}
	report, err := machinesynth.Diff(context.Background(), left, right)
	if err != nil {
		return fmt.Errorf("diff %s vs %s: %w", before, after, err)
	}
	if *jsonOutput {
		err = json.NewEncoder(os.Stdout).Encode(report)
	} else {
		_, err = io.WriteString(os.Stdout, renderDiff(report))
	}
	if err != nil {
		return err
	}
	if !report.Backward.Compatible {
		return exitStatus(1)
	}
	return nil
}

func renderDiff(r *machinesynth.DiffReport) string {
	var out strings.Builder
	out.WriteString("SEMANTIC DIFF (history; constructor names only)\n")
	names := func(title string, d machinesynth.DomainDiff) {
		fmt.Fprintf(&out, "%s: %d preserved", title, len(d.Preserved))
		if len(d.Preserved) > 0 {
			fmt.Fprintf(&out, " (%s)", strings.Join(d.Preserved, ", "))
		}
		if len(d.Added) > 0 {
			fmt.Fprintf(&out, ", added %s", strings.Join(d.Added, ", "))
		}
		if len(d.Removed) > 0 {
			fmt.Fprintf(&out, ", removed %s", strings.Join(d.Removed, ", "))
		}
		out.WriteByte('\n')
	}
	names("States", r.States)
	fmt.Fprintf(&out, "Initial: %s -> %s\n", r.Before.Initial, r.After.Initial)
	names("Events", r.Events)
	d := r.Transitions
	fmt.Fprintf(&out, "Transitions: %d preserved, %d added, %d modified, %d removed\n", d.Preserved, d.Added, d.Modified, d.Removed)
	for _, c := range d.Changes {
		switch {
		case c.Before == "":
			fmt.Fprintf(&out, "  + (%s, %s) -> %s\n", c.State, c.Event, c.After)
		case c.After == "":
			fmt.Fprintf(&out, "  - (%s, %s) -> %s\n", c.State, c.Event, c.Before)
		default:
			fmt.Fprintf(&out, "  ~ (%s, %s): %s -> %s\n", c.State, c.Event, c.Before, c.After)
		}
	}
	behavior := "EQUIVALENT"
	if r.Shared.Witness != nil {
		behavior = "DIFFERENT"
	}
	fmt.Fprintf(&out, "Shared histories: %s (%s, %d pairs checked)\n", behavior, r.Shared.Verdict, r.Shared.Pairs)
	witness := func(w *machinesynth.Difference) {
		path := strings.Join(w.Events, " -> ")
		if len(w.Events) == 0 {
			path = "<initial>"
		}
		state := func(label string) string {
			if label == "" {
				return "<unsupported>"
			}
			return label
		}
		fmt.Fprintf(&out, "  Witness: %s (before: %s, after: %s)\n", path, state(w.Before), state(w.After))
	}
	if r.Shared.Witness != nil {
		witness(r.Shared.Witness)
	}
	direction := func(name string, d machinesynth.Compatibility) {
		if d.Compatible {
			fmt.Fprintf(&out, "%s: COMPATIBLE\n", name)
			return
		}
		fmt.Fprintf(&out, "%s: INCOMPATIBLE\n", name)
		if d.Witness.Before == "" || d.Witness.After == "" {
			witness(d.Witness)
		}
	}
	direction("Backward", r.Backward)
	direction("Rollback", r.Rollback)
	return out.String()
}
