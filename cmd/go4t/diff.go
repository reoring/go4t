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
	"github.com/reoring/go4t/internal/recipe"
)

const diffUsage = "go4t diff --before OLD.gt --after NEW.gt [--before-binding OLD.json --after-binding NEW.json [--before-objects FILE.json] [--after-objects FILE.json]] [--json]"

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
	var oldAPI, newAPI apiPaths
	flags.Func("before-binding", "original machine binding", path(&oldAPI.binding))
	flags.Func("after-binding", "new machine binding", path(&newAPI.binding))
	flags.Func("before-objects", "objects saved by the original API", path(&oldAPI.objects))
	flags.Func("after-objects", "objects saved by the new API", path(&newAPI.objects))
	jsonOutput := flags.Bool("json", false, "emit a machine-readable comparison")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("diff: %w", err)
	}
	bound := oldAPI.binding != "" || newAPI.binding != "" || oldAPI.objects != "" || newAPI.objects != ""
	if before == "" || after == "" || flags.NArg() != 0 || bound && (oldAPI.binding == "" || newAPI.binding == "") {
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
	var oldInput, newInput recipe.APIInput
	if bound {
		if oldInput, err = oldAPI.read(); err != nil {
			return err
		}
		if newInput, err = newAPI.read(); err != nil {
			return err
		}
	}
	pair, err := machinesynth.Diff(context.Background(), left, right)
	if err != nil {
		return fmt.Errorf("diff %s vs %s: %w", before, after, err)
	}
	var report any = pair.Model
	compatible := pair.Model.Backward.Compatible
	var api *recipe.APIReport
	if bound {
		api, err = recipe.CompareAPI(pair, oldInput, newInput)
		if err != nil {
			return fmt.Errorf("diff: %w", err)
		}
		report, compatible = api, api.Backward.Compatible
	}
	if *jsonOutput {
		err = json.NewEncoder(os.Stdout).Encode(report)
	} else {
		text := renderDiff(pair.Model)
		if api != nil {
			text += renderAPI(api)
		}
		_, err = io.WriteString(os.Stdout, text)
	}
	if err != nil {
		return err
	}
	if !compatible {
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
