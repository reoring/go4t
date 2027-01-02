package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/token"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/extract"
	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/internal/population"
	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
)

// Preserve ordinary multi-file test and the single-property/replay wire.
// A campaign switch can follow --property, so examine the complete list.
func generatedTestMode(args []string) string {
	mode := ""
	for _, arg := range args {
		name, _, _ := strings.Cut(arg, "=")
		switch name {
		case "--property", "-property", "--replay", "-replay":
			mode = "property"
		case "--campaign", "-campaign", "--guide", "-guide", "--corpus", "-corpus",
			"--regressions", "-regressions", "--harvest", "-harvest", "--max-findings", "-max-findings":
			return "campaign"
		}
	}
	return mode
}

func runVerification(command string, args []string) error {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	// Synthesis also accepts an ordered list of revisions. Never rotate it.
	if command == "synth" || command == "controller" {
		return runSynthesis(flags, args)
	}
	// Allow the single target on either side of the flags.
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		args = append(slices.Clip(args[1:]), args[0])
	}
	switch command {
	case "diff":
		return runDiff(flags, args)
	case "extract":
		return runExtract(flags, args)
	case "verify":
		return runCompare(flags, args)
	case "explore":
		return runExplore(flags, args)
	case "abstract":
		return runAbstract(flags, args)
	case "prove":
		return runProve(flags, args)
	case "discover":
		return runDiscover(flags, args)
	case "linearize":
		return runLinearize(flags, args)
	case "shrink":
		return runShrink(flags, args)
	case "mutate":
		return runMutate(flags, args)
	case "simulate":
		return runSimulate(flags, args)
	case "test":
		if generatedTestMode(args) == "campaign" {
			return runCampaign(flags, args)
		}
		return runProperty(flags, args)
	default:
		return errors.New(usage)
	}
}

func runCompare(flags *flag.FlagSet, args []string) error {
	var c verification.Comparison
	flags.StringVar(&c.Function, "func", "", "Go function")
	base := flags.String("base", "", "base revision")
	head := flags.String("head", "", "candidate revision (default: working tree)")
	candidate := flags.String("candidate", "", "go4t function")
	against := flags.String("against", "", "Go package directory or file")
	flags.StringVar(&c.Engine, "engine", "finite", "finite or smt")
	flags.DurationVar(&c.Timeout, "timeout", 30*time.Second, "engine timeout")
	flags.Uint64Var(&c.Domain.Limit, "limit", 1000000, "maximum executions")
	flags.Func("ints", "inclusive low:high", func(s string) error {
		lo, hi, ok := strings.Cut(s, ":")
		a, errA := strconv.ParseInt(lo, 10, 64)
		b, errB := strconv.ParseInt(hi, 10, 64)
		if !ok || errA != nil || errB != nil || a > b || uint64(b)-uint64(a) >= 1000000 || c.Domain.Ints != nil {
			return errors.New("expected one inclusive low:high range of at most 1000000 int64 values")
		}
		c.Domain.Ints = make([]int64, int(uint64(b)-uint64(a))+1)
		for i := range c.Domain.Ints {
			c.Domain.Ints[i] = a + int64(i)
		}
		return nil
	})
	flags.Func("string", "included string (repeatable)", func(s string) error {
		if !utf8.ValidString(s) || slices.Contains(c.Domain.Strings, s) {
			return errors.New("expected distinct UTF-8 strings")
		}
		c.Domain.Strings = append(c.Domain.Strings, s)
		return nil
	})
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("verify: %w", err)
	}
	var explicitEngine, explicitLimit bool
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "engine":
			explicitEngine = true
		case "limit":
			explicitLimit = true
		}
	})
	hasDomain := c.Domain.Ints != nil || c.Domain.Strings != nil
	if *base != "" {
		if flags.NArg() > 1 || *against != "" || *candidate != "" || c.Timeout <= 0 || (c.Function != "" && !validName(c.Function)) {
			return errors.New(usage)
		}
		scope := "./..."
		if flags.NArg() == 1 {
			scope = flags.Arg(0)
		}
		if !explicitEngine && !hasDomain {
			c.Engine = "auto"
		}
		if c.Engine != "auto" && c.Engine != "finite" && c.Engine != "smt" {
			return errors.New("expected --engine auto, finite or smt")
		}
		if c.Engine != "finite" && hasDomain {
			return errors.New("finite domains require --engine finite")
		}
		enc := json.NewEncoder(os.Stdout)
		passed, err := verification.CompareRevisions(context.Background(), verification.RevisionRequest{
			Comparison: c, Base: *base, Head: *head, Scope: scope,
		}, func(r verification.RevisionReport) error { return enc.Encode(r) })
		if err != nil {
			return err
		}
		if !passed {
			return exitStatus(1)
		}
		return nil
	}
	if flags.NArg() != 1 || *head != "" {
		return errors.New(usage)
	}
	if c.Function == "" {
		c.Function = "decide"
	}
	if !validName(c.Function) {
		return errors.New("expected --func GoIdentifier")
	}
	if c.Timeout <= 0 {
		return errors.New("invalid verification bound")
	}
	if *candidate == "" {
		*candidate = c.Function
	}
	if !validName(*candidate) || *against == "" || (c.Engine != "finite" && c.Engine != "smt") {
		return errors.New(usage)
	}
	if c.Engine == "smt" && (hasDomain || explicitLimit) {
		return errors.New("--ints, --string and --limit require --engine finite")
	}
	program, err := verificationProgram(flags.Arg(0))
	if err != nil {
		return err
	}
	r, err := verification.Compare(context.Background(), verification.CompareRequest{
		Comparison: c, Against: *against, Program: program, Candidate: *candidate,
	})
	if err != nil {
		return err
	}
	return printVerification(r)
}

func runExplore(flags *flag.FlagSet, args []string) error {
	var req verification.ExploreRequest
	var progress progressOptions
	progress.register(flags)
	var traces traceOptions
	traces.register(flags)
	var pop populationOptions
	pop.register(flags, true)
	var options contractOptions
	options.register(flags)
	reach := flags.String("reach", "", "named reachability plan")
	history := flags.String("history", "", "named finite history monitor")
	vacuity := flags.Bool("analyze-vacuity", false, "check invariant over the complete finite state type")
	sensitivity := flags.Bool("sensitivity", false, "compare single transition edits")
	evidence := flags.String("emit-evidence", "", "new directory for exploration evidence")
	flags.StringVar(&req.Invariant, "invariant", "safe", "go4t invariant")
	flags.IntVar(&req.Limits.Depth, "depth", -1, "maximum event depth")
	flags.IntVar(&req.Limits.States, "states", 100000, "maximum visited states")
	flags.DurationVar(&req.Limits.Timeout, "timeout", 30*time.Second, "engine timeout")
	replay := flags.String("replay", "", "counterexample report file")
	test := flags.String("save-test", "", "new regression _test.go file for the candidate package")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("explore: %w", err)
	}
	if flags.NArg() != 1 || !validName(req.Invariant) || (*test != "" && !strings.HasSuffix(*test, "_test.go")) {
		return errors.New(usage)
	}
	if req.Limits.Timeout <= 0 || req.Limits.States < 0 || req.Limits.Depth < -1 {
		return errors.New("invalid verification bound")
	}
	input := flags.Arg(0)
	var reachMode, historyMode, analyze bool
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "history":
			historyMode = true
		case "reach", "emit-evidence":
			reachMode = true
		case "analyze-vacuity", "sensitivity":
			analyze = true
		}
	})
	if historyMode {
		if !validName(*history) || analyze || *reach != "" {
			return errors.New("explore: --history NAME cannot be combined with reach analysis")
		}
		return runHistory(flags, input, *history, *evidence, req.Limits)
	}
	if reachMode || analyze {
		if !validName(*reach) {
			return errors.New("explore: expected --reach NAME for reachability analysis")
		}
		if analyze {
			if !*vacuity {
				return errors.New("explore: --sensitivity requires --analyze-vacuity")
			}
			return runVacuity(flags, input, *reach, *evidence, req.Invariant, req.Limits, *sensitivity)
		}
		return runReach(flags, input, *reach, *evidence, req.Limits)
	}
	if err := progress.validateAbstraction(flags); err != nil {
		return err
	}
	if err := traces.validate(flags); err != nil {
		return err
	}
	if traces.name != "" {
		return traces.run(input, req.Limits, progress.edges, options)
	}
	if err := progress.validate(flags); err != nil {
		return err
	}
	if progress.name != "" {
		return progress.run(input, req.Limits, *replay, options)
	}
	if err := pop.validate(flags); err != nil {
		return err
	}
	if pop.name != "" {
		pop.search.States, pop.search.Depth = req.Limits.States, req.Limits.Depth
		return runPopulation(input, population.Request{Name: pop.name, Timeout: req.Limits.Timeout, States: req.Limits.States}, &pop.search, *replay, "")
	}
	in, tool, err := options.load(req.Invariant, "explore")
	if err != nil {
		return err
	}
	files, err := parseFiles([]string{input})
	if err != nil {
		return err
	}
	if in != nil {
		req.Contract, req.Tool = in, tool
		req.SourceDigest, err = modelDigest(files)
		if err != nil {
			return err
		}
	}
	req.Program, err = checkFiles(files, false)
	if err != nil {
		return err
	}
	req.Regression = *test != ""
	if *replay != "" {
		data, err := os.ReadFile(*replay)
		if err != nil {
			return err
		}
		req.Replay = new(contract.ModelReport)
		if in == nil {
			err = json.Unmarshal(data, &req.Replay.Report)
		} else {
			err = contract.DecodeStrict(data, req.Replay)
		}
		if err != nil {
			return err
		}
	}
	result, err := verification.Explore(context.Background(), req)
	if err != nil {
		return err
	}
	if in != nil {
		if err := options.recheck(in, "explore"); err != nil {
			return err
		}
		current, err := parseFiles([]string{input})
		if err != nil {
			return err
		}
		if digest, err := modelDigest(current); err != nil || digest != req.SourceDigest {
			return errors.New("explore: model changed during verification")
		}
	}
	if result.Test != nil {
		if err := driver.WriteNew(*test, result.Test); err != nil {
			return err
		}
	}
	if in == nil {
		return printVerification(result.Report)
	}
	if err := json.NewEncoder(os.Stdout).Encode(contract.ModelReport{Report: result.Report, Contract: result.Contract}); err != nil {
		return err
	}
	if !result.Verdict.Success() || result.Contract.Gate != contract.Ready {
		return exitStatus(1)
	}
	return nil
}

func verificationProgram(input string) (*types.Program, error) {
	files, err := parseFiles([]string{input})
	if err != nil {
		return nil, err
	}
	return checkFiles(files, false)
}

func printVerification(report verify.Report) error {
	if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
		return err
	}
	if !report.Verdict.Success() {
		return exitStatus(1)
	}
	return nil
}

func validName(s string) bool { return token.IsIdentifier(s) && s != "_" }

func runExtract(flags *flag.FlagSet, args []string) error {
	name := flags.String("func", "", "Go function")
	output := flags.String("o", "", "new .gt file")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("extract: %w", err)
	}
	if flags.NArg() != 1 {
		return errors.New(usage)
	}
	if !validName(*name) {
		return errors.New("expected --func GoIdentifier")
	}
	src, err := extract.Function(flags.Arg(0), *name)
	if err != nil {
		return fmt.Errorf("UNSUPPORTED: %w", err)
	}
	if err := checkExtraction(src, false); err != nil {
		return err
	}
	if *output == "" {
		_, err = os.Stdout.Write(src)
		return err
	}
	return driver.WriteNew(*output, src)
}

func checkExtraction(src []byte, fullTypes bool) error {
	file, err := parser.Parse(string(src))
	if err != nil {
		return fmt.Errorf("extracted program: %w", err)
	}
	file.Name = "original.gt"
	files, err := modules.LoadFiles([]*ast.File{file}, ".")
	if err != nil {
		return err
	}
	if _, err := checkFiles(files, fullTypes); err != nil {
		return fmt.Errorf("extracted program: %w", err)
	}
	return nil
}
