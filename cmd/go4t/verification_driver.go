package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	runtimefs "github.com/reoring/go4t"
	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/extract"
	"github.com/reoring/go4t/internal/gobridge"
	"github.com/reoring/go4t/internal/gosource"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/gosem"
	"github.com/reoring/go4t/verify/smt"
)

// The two packages are compiled in the same private module as the driver.
// Never add an export, a test or a module requirement to the user's package.
func (o verificationOptions) evaluate() (verify.Report, error) {
	var report verify.Report
	module, err := prepareBuildModule("")
	if err != nil {
		return report, err
	}
	defer module.close()
	if err := runtimefs.WriteEngines(filepath.Join(module.dir, "go4t")); err != nil {
		return report, err
	}
	files, err := parseFiles([]string{o.input})
	if err != nil {
		return report, err
	}
	program, err := checkFiles(files, false)
	if err != nil {
		return report, err
	}
	if err := module.checkForeign(program); err != nil {
		return report, err
	}
	generated, err := codegen.GenerateInDir(program, "candidate", module.dir, codegen.Options{})
	if err != nil {
		return report, err
	}
	if err := writePackage(module.dir, "candidate", generated); err != nil {
		return report, err
	}
	variants, err := mirrorVariants(generated["go4t_export.go"])
	if err != nil {
		return report, err
	}
	var driver string
	var original map[string][]byte
	if o.command == "explore" {
		driver, err = o.explorationDriver(variants["Event"])
	} else {
		original, err = stageGo(module.dir, "original", o.against, o.function, variants)
		if err == nil {
			driver = o.comparisonDriver(variants)
		}
	}
	if err != nil {
		return report, err
	}
	return o.executeVerification(module, driver, variants, original, generated, exportName(o.candidate))
}

func (o verificationOptions) executeVerification(module buildModule, driver string, variants map[string][]string, original, generated map[string][]byte, right string) (verify.Report, error) {
	var report verify.Report
	if err := os.WriteFile(filepath.Join(module.dir, "main.go"), []byte(driver), 0o600); err != nil {
		return report, err
	}
	bin := filepath.Join(module.dir, "driver")
	buildCmd := goBuildCommand(module.dir, ".", bin, true)
	buildCmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	if err := buildCmd.Run(); err != nil {
		return report, fmt.Errorf("build verification driver: %w", err)
	}
	var args []string
	if o.engine == "smt" {
		if o.formula == nil {
			f, err := gosem.Difference(original, generated, o.function, right)
			if err != nil {
				return verify.Report{Verdict: verify.Unsupported, Reason: err.Error()}, nil
			}
			o.formula = &f
		}
		ctx, cancel := context.WithTimeout(context.Background(), o.limits.Timeout)
		defer cancel()
		result := smt.Solve(ctx, *o.formula)
		if result.Verdict != verify.Counterexample {
			return result, nil
		}
		for _, input := range result.Inputs {
			args = append(args, fmt.Sprint(input))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), o.limits.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = module.dir
	cmd.Stderr = os.Stderr
	if o.engine == "finite" {
		data, err := json.Marshal(o.domain)
		if err != nil {
			return report, err
		}
		cmd.Stdin = bytes.NewReader(data)
	}
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return verify.Report{Verdict: verify.Bounded, Reason: "execution timeout"}, nil
	}
	if err != nil {
		return report, fmt.Errorf("run verification driver: %w", err)
	}
	if !json.Valid(out) {
		return report, errors.New("expected a single verification report; check that the package does not write to stdout")
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber() // witness int64 values must survive the process boundary
	if err := dec.Decode(&report); err != nil {
		return report, err
	}
	if o.engine == "smt" && report.Verdict != verify.Counterexample {
		return verify.Report{Verdict: verify.Unknown, Reason: "solver witness did not reproduce"}, nil
	}
	if report.Verdict == verify.Counterexample && o.test != "" {
		if err := o.saveTest(report.Events, variants["Event"]); err != nil {
			return report, err
		}
	}
	return report, nil
}

func writePackage(root, name string, sources map[string][]byte) error {
	dir := filepath.Join(root, name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	return emitModules(dir, sources)
}

func stageGo(root, slot, path, name string, variants map[string][]string) (map[string][]byte, error) {
	pkg, err := gosource.Select(path)
	if err != nil {
		return nil, err
	}
	if len(pkg.SFiles) != 0 {
		return nil, errors.New("UNSUPPORTED: expected a pure Go package")
	}
	original := make(map[string][]byte, len(pkg.GoFiles))
	// Revision comparisons require a closed pure body. Isolate it also for
	// application packages whose unrelated dependencies aren't in the driver.
	if variants == nil || slices.ContainsFunc(pkg.Imports, func(path string) bool {
		first, _, _ := strings.Cut(path, "/")
		return strings.Contains(first, ".") && !strings.HasPrefix(path, "github.com/reoring/go4t/rt")
	}) {
		loaded, err := extract.Load(path)
		if err != nil {
			return nil, err
		}
		original, err = loaded.Original(name)
		if err != nil {
			return nil, err
		}
	} else {
		for _, file := range pkg.GoFiles {
			data, err := os.ReadFile(filepath.Join(pkg.Dir, file))
			if err != nil {
				return nil, err
			}
			original[file] = data
		}
	}
	structs := make(map[string]bool)
	found := false
	for file, data := range original {
		f, err := parser.ParseFile(token.NewFileSet(), file, data, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == name {
				found = true
			}
			if d, ok := decl.(*ast.GenDecl); ok && d.Tok == token.TYPE {
				for _, spec := range d.Specs {
					t := spec.(*ast.TypeSpec)
					if _, ok := t.Type.(*ast.StructType); ok {
						structs[t.Name.Name] = true
					}
				}
			}
		}
	}
	if !found {
		return nil, fmt.Errorf("no Go function %s in %s", name, path)
	}
	if pkg.Name == "main" {
		return nil, errors.New("UNSUPPORTED: --against requires an importable Go package, not main")
	}
	for key, constructors := range variants {
		if strings.HasPrefix(key, "original.") || !strings.HasSuffix(constructors[0], "{}") {
			continue
		}
		all := true
		for _, ctor := range constructors {
			all = all && structs[strings.TrimSuffix(ctor, "{}")]
		}
		if all {
			variants["original."+key] = constructors
		}
	}
	if err := writePackage(root, slot, original); err != nil {
		return nil, err
	}
	bridge, err := gobridge.Source(original, name)
	if err != nil && !errors.Is(err, gobridge.ErrUnsupported) {
		return nil, err
	}
	// The mirror's sealed sums and int enums already have an explicit ABI.
	if err != nil || len(variants) != 0 {
		if variants == nil {
			return nil, fmt.Errorf("unsupported Go comparison signature: %w", err)
		}
		bridge = []byte(fmt.Sprintf("package %s\nvar Go4tReference = %s\n", pkg.Name, name))
	}
	if err := writeNew(filepath.Join(root, slot, "go4t_reference.go"), bridge); err != nil {
		return nil, err
	}
	return original, nil
}

// Read the exported ABI, not erased implementation names. An enum is one
// typed iota group; sum constructors carry the mirror's sealed marker method.
func mirrorVariants(src []byte) (map[string][]string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), "go4t_export.go", src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	result := make(map[string][]string)
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			if d.Tok != token.CONST {
				continue
			}
			typ, ok := d.Specs[0].(*ast.ValueSpec).Type.(*ast.Ident)
			if !ok {
				return nil, errors.New("unrecognized mirror enum")
			}
			for _, s := range d.Specs {
				result[typ.Name] = append(result[typ.Name], s.(*ast.ValueSpec).Names[0].Name)
			}
		case *ast.FuncDecl:
			if d.Recv != nil && strings.HasPrefix(d.Name.Name, "is") {
				key := strings.TrimPrefix(d.Name.Name, "is")
				ctor := d.Recv.List[0].Type.(*ast.Ident).Name
				result[key] = append(result[key], ctor+"{}")
			}
		}
	}
	return result, nil
}

const driverHead = `package main
import (
 "os"
 "encoding/json"
 candidate "go4trun/candidate"
 "github.com/reoring/go4t/verify"
)
`

func (o verificationOptions) comparisonDriver(variants map[string][]string) string {
	var b strings.Builder
	b.WriteString(driverHead)
	b.WriteString(`import original "go4trun/original"
import "github.com/reoring/go4t/verify/finite"
`)
	fn := exportName(o.candidate)
	if o.engine == "smt" {
		fmt.Fprintf(&b, `import "strconv"
func main() {
 var inputs []any
 for _, s := range os.Args[1:] {
  if s == "true" || s == "false" { inputs = append(inputs,s == "true") } else {
   n, err := strconv.ParseInt(s,10,64); if err != nil { panic(err) }; inputs = append(inputs,n)
  }
 }
 var result verify.Report = finite.Replay(original.Go4tReference,candidate.%s,inputs)
`, fn)
	} else {
		b.WriteString(`func main() {
 var domain verify.Domain
 if err := json.NewDecoder(os.Stdin).Decode(&domain); err != nil { panic(err) }
 domain.Variants = map[string][]any{
`)
		keys := make([]string, 0, len(variants))
		for key := range variants {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			prefix := "candidate."
			if strings.HasPrefix(key, "original.") {
				prefix = "original."
			}
			fmt.Fprintf(&b, "%q: {%s%s},\n", key, prefix, strings.Join(variants[key], ","+prefix))
		}
		fmt.Fprintf(&b, "}\nresult := finite.Compare(original.Go4tReference,candidate.%s,domain)\n", fn)
	}
	b.WriteString("if err := finite.Encode(json.NewEncoder(os.Stdout),result); err != nil { panic(err) }\n}\n")
	return b.String()
}

func (o verificationOptions) explorationDriver(events []string) (string, error) {
	if len(events) == 0 || strings.HasSuffix(events[0], "{}") {
		return "", errors.New("UNSUPPORTED: expected a nullary Event enum")
	}
	args := fmt.Sprintf("candidate.Initial(), []candidate.Event{candidate.%s}, candidate.Step, candidate.%s", strings.Join(events, ",candidate."), exportName(o.invariant))
	call := fmt.Sprintf("explore.Search(%s,verify.Limits{States:%d,Depth:%d,Timeout:%d})", args, o.limits.States, o.limits.Depth, o.limits.Timeout)
	if o.replay != "" {
		data, err := os.ReadFile(o.replay)
		if err != nil {
			return "", err
		}
		var trace verify.Report
		if err := json.Unmarshal(data, &trace); err != nil {
			return "", err
		}
		if trace.Verdict != verify.Counterexample {
			return "", errors.New("expected a COUNTEREXAMPLE report")
		}
		call = fmt.Sprintf("explore.Replay(%s,%#v)", args, trace.Events)
	}
	return driverHead + `import "github.com/reoring/go4t/explore"
func main(){
 var result verify.Report = ` + call + `
 if err := json.NewEncoder(os.Stdout).Encode(result); err != nil { panic(err) }
}
`, nil
}

// The emitted test is intentionally red while the counterexample still holds.
func (o verificationOptions) saveTest(path, alphabet []string) error {
	var events []string
	for _, name := range path {
		ctor := "Event" + name
		if !validName(ctor) || !slices.Contains(alphabet, ctor) {
			return fmt.Errorf("unknown event %q", name)
		}
		events = append(events, ctor)
	}
	src, err := format.Source([]byte(fmt.Sprintf(`package candidate
import "testing"
func TestInvariantTrace(t *testing.T) {
 s := Initial()
 if !%[1]s(s) { t.Fatal("unsafe initial state") }
 for i, e := range []Event{%[2]s} {
  s = Step(s,e)
  if !%[1]s(s) { t.Fatalf("event %%d (%%v): %%+v",i+1,e,s) }
 }
}`, exportName(o.invariant), strings.Join(events, ","))))
	if err != nil {
		return err
	}
	return writeNew(o.test, src)
}
