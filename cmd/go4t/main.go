// Command go4t checks, builds, runs, tests, evaluates sources, and binds Go packages.
// Several files form one program (same package, mutually visible declarations);
// the first input names the default binary and generated-source directory.
// Successful checks report non-fatal warnings to stderr before continuing.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/extract"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/lsp"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/types"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		var status exitStatus
		if errors.As(err, &status) {
			os.Exit(int(status))
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

const usage = "go4t:1:1: usage: go4t init <module-path> | go4t get <path>@<version> | go4t check [--full-types] [--trace-rewrites[=LAW]] FILE.gt|DIR... | go4t build [--full-types] [-o FILE | --emit-go DIR [--package NAME]] FILE.gt|DIR... | go4t run [--full-types] FILE.gt|DIR... [-- args...] | go4t test FILE.gt|DIR... | go4t eval 'EXPR' [FILE.gt|DIR...] | go4t bind IMPORT [FILE.gt|DIR...] [-o FILE.gt|DIR] [--prefix STR] [--shim DIR] | go4t lsp | go4t fmt [-w|-d|-l] FILE...|DIR | go4t extract DIR --func NAME [-o FILE.gt] | go4t verify --against DIR FILE.gt|DIR | go4t verify --base REV [--head REV] [./...] | go4t analyze ./... | go4t abstract FILE.gt|DIR (--plan NAME | --preserve-invariant NAME | --preserve-conformance NAME | --preserve-progress NAME) [--emit-model DIR | --check DIR] | go4t explore FILE.gt|DIR --invariant NAME [--contract FILE [--receipt FILE]...] | go4t explore FILE.gt|DIR --conformance NAME [--coverage transitions] --emit-traces DIR | go4t explore FILE.gt|DIR --progress NAME [--using-abstraction DIR] [--fairness none|declared] [--suggest-fairness] [--replay REPORT] | go4t explore FILE.gt|DIR --population NAME --size N [--symmetry auto] [--replay REPORT] | go4t prove FILE.gt|DIR [--population NAME | --composition NAME] [--invariant NAME] [--candidate NAME]... [--strengthen auto] [--emit-proof DIR] | go4t prove FILE.gt|DIR --engine cegar [--backend native|hybrid] [--predicate NAME]... [--invariant NAME] [--allowed NAME] [--require-simulation] [--emit-proof DIR | --check DIR] [--emit-discovery DIR] | go4t discover FILE.gt|DIR [--family NAME] [--emit-proof DIR | --check DIR | --baseline DIR | --require FILE] | go4t freshness POLICY.gt [--go DIR --func NAME [--against DIR]] [--replay REPORT] | go4t synth FILE.gt [--plan auto] [-o FILE.gt | --against DIR --func NAME [--domain FILE.json] [--contract FILE [--receipt FILE]...] --emit-go DIR] | go4t controller FILE.gt -o DIR" +
	" | " + probeUsage +
	" | " + machineUsage +
	" | " + diffUsage +
	" | " + scalarUsage +
	" | " + interactiveUsage +
	" | " + incrementalUsage +
	" | go4t linearize MODEL --history FILE [--shrink prefix|core] [--emit-evidence DIR | --check-core DIR]" +
	" | go4t shrink MODEL --witness FILE [--emit-witness DIR] | go4t mutate FILE.gt --plan FILE [--analyze-survivors | --guide-survivors] [--suggest-laws] [--emit-report DIR]" +
	" | go4t explore MODEL (--reach NAME [--analyze-vacuity [--sensitivity]] | --history NAME) [--emit-evidence DIR]" +
	" | go4t simulate MODEL (--scenario NAME [--seed N] [--steps N] [--guide NAME --trials N] [--emit-evidence DIR] | --replay DIR)" +
	" | go4t test MODEL (--property NAME [--trials N] [--seed N] [--shrink] [--emit-witness DIR] | --replay DIR)" +
	" | go4t test MODEL (--campaign NAME | --property NAME --guide NAME) [--harvest first|all] [--regressions DIR] [--corpus DIR] [--emit-report DIR]"

func run(args []string) error {
	if len(args) > 1 {
		switch args[0] {
		case "analyze":
			return runTree(args[0], args[1:])
		case "check", "explore":
			for _, arg := range args[1:] {
				if arg == "..." || strings.HasSuffix(arg, "/...") {
					return runTree(args[0], args[1:])
				}
			}
		}
	}
	if len(args) > 0 && args[0] == "init" {
		return runInit(args[1:])
	}
	if len(args) > 0 && args[0] == "get" {
		return runGet(args[1:])
	}
	if len(args) > 0 && args[0] == "lsp" {
		if len(args) != 1 {
			return errors.New(usage)
		}
		return lsp.Serve(os.Stdin, os.Stdout, lsp.Options{
			GoBinder: func(directory string) modules.GoBinder { return newGoImportBinder(directory) },
		})
	}
	if len(args) > 0 && args[0] == "bind" {
		return runBind(args[1:])
	}
	if len(args) > 0 && args[0] == "fmt" {
		return runFmt(args[1:], os.Stdout)
	}
	if len(args) < 2 {
		return errors.New(usage)
	}
	command := args[0]
	switch command {
	case "extract", "verify", "explore", "prove", "synth", "controller", "diff", "abstract", "discover", "linearize", "shrink", "mutate", "simulate":
		return runVerification(command, args[1:])
	case "observe", "amplify":
		return runProbe(command, args[1:])
	case "freshness":
		return runFreshness(args[1:])
	case "test":
		if generatedTestMode(args[1:]) != "" {
			return runVerification(command, args[1:])
		}
		return testFiles(args[1:])
	case "eval":
		return evalExpression(args[1], args[2:])
	case "check", "build", "run":
	default:
		return errors.New(usage)
	}
	build := buildFlags{goPackage: "main"}
	if command == "build" {
		var err error
		args, build, err = buildOptions(args)
		if err != nil {
			return err
		}
	}
	var inputs, progArgs []string
	var opts checkOptions
	rest := args[1:]
	for i, arg := range rest {
		if arg == "--" {
			if command != "run" {
				return errors.New(usage)
			}
			progArgs = rest[i+1:]
			break
		}
		if (command == "check" || arg == "--full-types") && opts.parseFlag(arg) {
			continue
		}
		if strings.HasPrefix(arg, "-") {
			return errors.New(usage)
		}
		inputs = append(inputs, arg)
	}
	if len(inputs) == 0 {
		return errors.New(usage)
	}
	if command == "check" {
		return opts.checkDirect(inputs, new(extract.Session))
	}
	file := inputs[0]
	if command == "build" && build.emitGo == "" {
		var err error
		build.outputFile, err = buildOutput(file, build.outputFile)
		if err != nil {
			return err
		}
	}
	outputDir := build.emitGo
	if outputDir == "" {
		outputDir = strings.TrimSuffix(file, filepath.Ext(file)) + "_gen"
		if info, statErr := os.Stat(file); statErr == nil && info.IsDir() {
			outputDir = filepath.Join(file, "_gen")
		}
	}
	dir, err := filepath.Abs(outputDir)
	if err != nil {
		return diagnostic(file, err)
	}
	root := buildModuleRoot(dir)
	if command == "build" && root == "" {
		base, err := inputDirectory(inputs)
		if err != nil {
			return diagnostic(file, err)
		}
		root = buildModuleRoot(base)
	}
	module, err := driver.PrepareBuildModule(root)
	if err != nil {
		return err
	}
	defer module.Close()
	sourceDir := dir
	if module.Temporary() && (command == "run" || build.emitGo == "") {
		sourceDir = filepath.Join(module.Dir, "prog")
		if command == "run" {
			dir = sourceDir
		}
	}
	binder := newGoImportBinder(module.Dir)
	binder.outputDir = sourceDir
	files, err := parseFiles(inputs, modules.Options{GoBinder: binder})
	if err != nil {
		return err
	}
	program, err := checkFiles(files, opts.fullTypes)
	if err != nil {
		return err
	}
	if build.goPackage == "main" && program.Main == nil {
		entry := files[len(files)-1].Files[0].Name
		return diagnostic(entry, fmt.Errorf("%s: an executable needs func main() IO[Unit]; use build --emit-go DIR --package NAME for a library without main", command))
	}

	if err := module.CheckForeign(program); err != nil {
		return err
	}
	sources, err := codegen.GenerateInDir(program, build.goPackage, module.Dir, codegen.Options{PrepareExterns: binder.emitShims})
	if err != nil {
		var generated *types.Error
		if errors.As(err, &generated) {
			generated.Msg = generated.Message(opts.fullTypes)
		}
		return diagnostic(file, err)
	}
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		return diagnostic(file, err)
	}
	if err := emitModules(sourceDir, sources); err != nil {
		return diagnostic(file, err)
	}
	if sourceDir != dir {
		if err := retainBuildSources(dir, sources, binder.emitted); err != nil {
			return diagnostic(file, err)
		}
	}
	if command == "build" && build.emitGo != "" {
		return nil
	}
	relative, err := filepath.Rel(module.Dir, sourceDir)
	if err != nil {
		return diagnostic(file, err)
	}
	source := "./" + filepath.ToSlash(relative)
	if command == "build" {
		return buildBinary(module.Dir, source, file, build.outputFile, false)
	}
	return execute(module.Dir, source, file, progArgs)
}

func printRewrite(s laws.RewriteStep) {
	changed := "unchanged"
	switch {
	case s.LeftChanged && s.RightChanged:
		changed = "both"
	case s.LeftChanged:
		changed = "LHS"
	case s.RightChanged:
		changed = "RHS"
	}
	fmt.Fprintf(os.Stderr, "%s:%s: law %s: rewrite %s [%s]\n", s.File, s.Pos, s.Law, s.Lemma, changed)
	if s.Pattern != "" {
		fmt.Fprintf(os.Stderr, "  pattern: %s\n", s.Pattern)
	}
	fmt.Fprintf(os.Stderr, "  LHS: %s\n  RHS: %s\n", s.LHS, s.RHS)
}

func (o checkOptions) checkProgram(program *types.Program) error {
	warningsBefore := len(program.Warnings)
	var trace func(laws.RewriteStep)
	if o.traceRewrites {
		trace = printRewrite
	}
	failures := laws.CheckWithRewriteTrace(program, o.traceLaw, trace)
	for _, warning := range program.Warnings[warningsBefore:] {
		printWarning("go4t", warning)
	}
	for _, notice := range laws.SampleNotices(program) {
		fmt.Fprintln(os.Stderr, notice)
	}
	for _, failure := range failures {
		fmt.Fprintln(os.Stderr, diagnostic("go4t", failure))
	}
	if len(failures) != 0 {
		return exitStatus(1)
	}
	return nil
}

func buildBinary(root, source, file, output string, temporary bool) error {
	build := driver.GoBuildCommand(context.Background(), root, source, output, temporary)
	if err := build.Run(); err != nil {
		return diagnostic(file, fmt.Errorf("go build: %w", err))
	}
	return nil
}

func execute(root, source, file string, progArgs []string) error {
	// Build to a temporary binary and exec it directly: `go run` collapses
	// every non-zero program exit into status 1 and prints "exit status N",
	// which would hide the program's own exit code (see `exit`).
	tmp, err := os.MkdirTemp("", "go4t-run-")
	if err != nil {
		return diagnostic(file, err)
	}
	defer os.RemoveAll(tmp)
	bin := filepath.Join(tmp, "prog")
	if err := buildBinary(root, source, file, bin, true); err != nil {
		return err
	}
	process := exec.Command(bin, progArgs...)
	process.Stdin, process.Stdout, process.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := process.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exitStatus(exit.ExitCode())
		}
		return diagnostic(file, fmt.Errorf("run: %w", err))
	}
	return nil
}

type exitStatus int

func (s exitStatus) Error() string { return fmt.Sprintf("program exited with status %d", s) }

func parseFiles(inputs []string, options ...modules.Options) ([]*ast.Module, error) {
	if len(options) == 0 {
		base, err := inputDirectory(inputs)
		if err != nil {
			return nil, err
		}
		options = append(options, modules.Options{GoBinder: newGoImportBinder(base)})
	}
	modules, err := modules.Load(inputs, options...)
	if err != nil {
		file := "go4t"
		if len(inputs) != 0 {
			file = inputs[0]
		}
		return nil, diagnostic(file, err)
	}
	return modules, nil
}

func checkFiles(modules []*ast.Module, fullTypes bool) (*types.Program, error) {
	program, err := types.Check(modules)
	if err != nil {
		var checked *types.Error
		if errors.As(err, &checked) {
			checked.Msg = checked.Message(fullTypes)
		}
		return nil, diagnostic("go4t", err)
	}
	for _, warning := range program.Warnings {
		printWarning("go4t", warning)
	}
	return program, nil
}

func emitModules(dir string, sources map[string][]byte) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || sources[entry.Name()] != nil {
			continue
		}
		name := filepath.Join(dir, entry.Name())
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		if strings.HasPrefix(string(data), "// Code generated by go4t. DO NOT EDIT.") {
			if err := os.Remove(name); err != nil {
				return err
			}
		}
	}
	return driver.WriteSources(dir, sources)
}

func moduleRoot(dir string) (string, error) {
	for {
		info, err := os.Stat(filepath.Join(dir, "go.mod"))
		if err == nil && !info.IsDir() {
			return dir, nil
		}
		if err != nil && !os.IsNotExist(err) {
			return "", fmt.Errorf("find module root: %w", err)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no go.mod found above input directory")
		}
		dir = parent
	}
}
