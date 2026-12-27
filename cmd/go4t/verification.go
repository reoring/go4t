package main

import (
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
	"unicode"
	"unicode/utf8"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/extract"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/verify"
)

type verificationOptions struct {
	formula                                                                               *verify.Formula // already translated when auto chose the SMT engine
	command, input, against, function, candidate, invariant, output, engine, replay, test string
	domain                                                                                verify.Domain
	limits                                                                                verify.Limits
}

func runVerification(command string, args []string) error {
	o := verificationOptions{command: command}
	var base, head string
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	switch command {
	case "extract":
		flags.StringVar(&o.function, "func", "", "Go function")
		flags.StringVar(&o.output, "o", "", "new .gt file")
	case "verify":
		flags.StringVar(&o.function, "func", "", "Go function")
		flags.StringVar(&base, "base", "", "base revision")
		flags.StringVar(&head, "head", "", "candidate revision (default: working tree)")
		flags.StringVar(&o.candidate, "candidate", "", "go4t function")
		flags.StringVar(&o.against, "against", "", "Go package directory or file")
		flags.StringVar(&o.engine, "engine", "finite", "finite or smt")
		flags.Uint64Var(&o.domain.Limit, "limit", 1000000, "maximum executions")
		flags.Func("ints", "inclusive low:high", func(s string) error {
			lo, hi, ok := strings.Cut(s, ":")
			a, errA := strconv.ParseInt(lo, 10, 64)
			b, errB := strconv.ParseInt(hi, 10, 64)
			if !ok || errA != nil || errB != nil || a > b || uint64(b)-uint64(a) >= 1000000 || o.domain.Ints != nil {
				return errors.New("expected one inclusive low:high range of at most 1000000 int64 values")
			}
			o.domain.Ints = make([]int64, int(uint64(b)-uint64(a))+1)
			for i := range o.domain.Ints {
				o.domain.Ints[i] = a + int64(i)
			}
			return nil
		})
		flags.Func("string", "included string (repeatable)", func(s string) error {
			if !utf8.ValidString(s) || slices.Contains(o.domain.Strings, s) {
				return errors.New("expected distinct UTF-8 strings")
			}
			o.domain.Strings = append(o.domain.Strings, s)
			return nil
		})
	case "explore":
		flags.StringVar(&o.invariant, "invariant", "safe", "go4t invariant")
		flags.IntVar(&o.limits.Depth, "depth", -1, "maximum event depth")
		flags.IntVar(&o.limits.States, "states", 100000, "maximum visited states")
		flags.StringVar(&o.replay, "replay", "", "counterexample report file")
		flags.StringVar(&o.test, "save-test", "", "new regression _test.go file for the candidate package")
	}
	if command != "extract" {
		flags.DurationVar(&o.limits.Timeout, "timeout", 30*time.Second, "engine timeout")
	}
	// Allow the single target on either side of the flags.
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		args = append(slices.Clip(args[1:]), args[0])
	}
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("%s: %w", command, err)
	}
	if base != "" {
		if flags.NArg() > 1 || o.against != "" || o.candidate != "" || o.limits.Timeout <= 0 ||
			(o.function != "" && !validName(o.function)) {
			return errors.New(usage)
		}
		o.input = "./..."
		if flags.NArg() == 1 {
			o.input = flags.Arg(0)
		}
		explicit := false
		flags.Visit(func(f *flag.Flag) {
			if f.Name == "engine" {
				explicit = true
			}
		})
		if !explicit && o.domain.Ints == nil && o.domain.Strings == nil {
			o.engine = "auto"
		}
		if o.engine != "auto" && o.engine != "finite" && o.engine != "smt" {
			return errors.New("expected --engine auto, finite or smt")
		}
		if o.engine != "finite" && (o.domain.Ints != nil || o.domain.Strings != nil) {
			return errors.New("finite domains require --engine finite")
		}
		return o.compareRevisions(base, head)
	}
	if flags.NArg() != 1 || head != "" {
		return errors.New(usage)
	}
	o.input = flags.Arg(0)
	if command == "verify" && o.function == "" {
		o.function = "decide"
	}
	if command != "explore" && !validName(o.function) {
		return errors.New("expected --func GoIdentifier")
	}
	if command == "extract" {
		return o.extract()
	}
	if o.limits.Timeout <= 0 || o.limits.States < 0 || o.limits.Depth < -1 {
		return errors.New("invalid verification bound")
	}
	if command == "verify" {
		if o.candidate == "" {
			o.candidate = o.function
		}
		if !validName(o.candidate) || o.against == "" || (o.engine != "finite" && o.engine != "smt") {
			return errors.New(usage)
		}
		if o.engine == "smt" {
			hasDomain := false
			flags.Visit(func(f *flag.Flag) {
				switch f.Name {
				case "ints", "string", "limit":
					hasDomain = true
				}
			})
			if hasDomain {
				return errors.New("--ints, --string and --limit require --engine finite")
			}
		}
	} else if !validName(o.invariant) || (o.test != "" && !strings.HasSuffix(o.test, "_test.go")) {
		return errors.New(usage)
	}
	report, err := o.evaluate()
	if err != nil {
		return err
	}
	if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
		return err
	}
	if report.Verdict == verify.Proved || report.Verdict == verify.Exhaustive {
		return nil
	}
	return exitStatus(1)
}

func validName(s string) bool { return token.IsIdentifier(s) && s != "_" }

func exportName(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

func (o verificationOptions) extract() error {
	src, err := extract.Function(o.input, o.function)
	if err != nil {
		return fmt.Errorf("UNSUPPORTED: %w", err)
	}
	if err := checkExtraction(src, false); err != nil {
		return err
	}
	if o.output == "" {
		_, err = os.Stdout.Write(src)
		return err
	}
	return writeNew(o.output, src)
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

func writeNew(name string, data []byte) error {
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}
