package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/reoring/go4t/extract"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/internal/nativesynth"
	"github.com/reoring/go4t/verify"
)

type nativeOptions struct {
	against, function, domain, output string
	autoPlan                          bool
	limit                             uint64
	timeout                           time.Duration
}

func (o *nativeOptions) register(f *flag.FlagSet) {
	f.StringVar(&o.against, "against", "", "Go package in the current module")
	f.StringVar(&o.function, "func", "", "original package function")
	f.StringVar(&o.domain, "domain", "", "JSON domains for open Go inputs")
	f.StringVar(&o.output, "emit-go", "", "fresh review directory")
	f.Uint64Var(&o.limit, "limit", 1000000, "maximum raw comparisons")
	f.DurationVar(&o.timeout, "timeout", 30*time.Second, "comparison deadline")
}

func (o nativeOptions) selected(f *flag.FlagSet) bool {
	selected := false
	f.Visit(func(v *flag.Flag) {
		if v.Name != "o" && v.Name != "plan" {
			selected = true
		}
	})
	return selected
}

func (o nativeOptions) run(input, out string) error {
	if out != "" || o.against == "" || !validName(o.function) || o.output == "" || o.limit == 0 || o.timeout <= 0 {
		return errors.New("synth: expected FILE.gt --against DIR --func NAME [--domain FILE.json] --emit-go NEW_DIR [--limit N] [--timeout DURATION], with positive limits and no -o")
	}
	if err := freshOutput(o.output); err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	root, err := moduleRoot(cwd)
	if err != nil {
		return err
	}
	against, err := filepath.Abs(o.against)
	if err != nil {
		return err
	}
	against, err = filepath.EvalSymlinks(against)
	if err != nil {
		return err
	}
	info, err := os.Stat(against)
	if err != nil {
		return err
	}
	mod, err := moduleRoot(against)
	if err != nil {
		return err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	if !info.IsDir() || mod != root {
		return errors.New("synth: --against must be a package directory in the invoking module")
	}
	req := nativesynth.Request{Input: input, Against: against, Function: o.function, Limit: o.limit, AutoPlan: o.autoPlan}
	req.Source, err = os.ReadFile(input)
	if err != nil {
		return err
	}
	if o.domain != "" {
		req.Domain, err = os.ReadFile(o.domain)
		if err != nil {
			return err
		}
	}
	// The CLI owns this process. Keep the invoking build context (notably
	// GOWORK and build tags), but require all dependencies to be local.
	for _, setting := range []struct{ k, v string }{{"GOPROXY", "off"}, {"GONOPROXY", "none"}, {"GOVCS", "*:off"}} {
		if err := os.Setenv(setting.k, setting.v); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), o.timeout)
	defer cancel()
	report, files, ref := nativesynth.Run(ctx, req)
	if report.Verdict == verify.Exhaustive {
		if err = extract.RecheckNative(ref); err != nil {
			report.Phase, report.Reason, report.Verdict = "snapshot", err.Error(), verify.Unknown
		} else if err = ctx.Err(); err != nil {
			report.Phase, report.Reason, report.Verdict = "snapshot", err.Error(), verify.Bounded
		}
	}
	data, err := json.Marshal(report)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if report.Verdict == verify.Exhaustive {
		files["evidence.json"] = data
		if err := publishNative(o.output, files); err != nil {
			return err
		}
	}
	if _, err := os.Stdout.Write(data); err != nil {
		return err
	}
	if report.Verdict != verify.Exhaustive {
		fmt.Fprintf(os.Stderr, "%s: %s: %s\n", input, report.Phase, report.Reason)
		return exitStatus(1)
	}
	return nil
}

func freshOutput(dir string) error {
	if _, err := os.Lstat(dir); err == nil {
		return fmt.Errorf("synth: refusing to replace existing destination %s", dir)
	} else if !os.IsNotExist(err) {
		return err
	}
	return nil
}

func publishNative(dir string, files map[string][]byte) error {
	dir = filepath.Clean(dir)
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(parent, ".go4t-review-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := driver.WriteSources(staging, files); err != nil {
		return err
	}
	if err := freshOutput(dir); err != nil {
		return err
	}
	return os.Rename(staging, dir)
}
