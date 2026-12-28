package verification

import (
	"context"
	"fmt"
	goast "go/ast"
	goparser "go/parser"
	"go/token"
	gotypes "go/types"
	"slices"
	"strings"
	"time"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/internal/native"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
)

// CompareCore compares the candidate's actual scalar declaration with the
// ordinary Go export. Neither the decision tree nor raw reachability is an
// oracle: finite.Compare varies every Bool, last axis fastest.
func CompareCore(ctx context.Context, stage native.Stage, candidate native.Candidate, index int) (verify.Report, error) {
	if err := ctx.Err(); err != nil {
		return verify.Report{}, err
	}
	// Apply the synthesis row budget independently, before shifting.
	if len(stage.Axes) == 0 {
		return verify.Report{}, fmt.Errorf("UNSUPPORTED: native core requires a nonempty Bool record")
	}
	if len(stage.Axes) > 14 {
		return verify.Report{Verdict: verify.Bounded, Reason: "native core input row limit exceeded (16384)"}, nil
	}
	expected := uint64(1) << len(stage.Axes)
	core, err := nativeCoreDecl(candidate, index)
	if err != nil {
		return verify.Report{}, err
	}
	program, err := nativeCoreProgram(stage)
	if err != nil {
		return verify.Report{}, err
	}
	module, err := driver.New()
	if err != nil {
		return verify.Report{}, err
	}
	defer module.Close()
	checked, err := generate(module, program)
	if err != nil {
		return verify.Report{}, err
	}
	source, err := nativeCoreDriver(stage, checked.Exports, candidate.Cores[index], core, expected)
	if err != nil {
		return verify.Report{}, err
	}
	if err := module.Build(ctx, source); err != nil {
		return verify.Report{}, err
	}
	report, err := module.Run(ctx, 30*time.Second, nil)
	if err == nil && report.Verdict.Success() && (report.Verdict != verify.Exhaustive || report.Checked != expected) {
		report.Reason = fmt.Sprintf("invalid native core evidence: %s after %d of %d rows", report.Verdict, report.Checked, expected)
		report.Verdict = verify.Unknown
	}
	return report, err
}

func nativeCoreDecl(candidate native.Candidate, index int) ([]byte, error) {
	if index < 0 || index >= len(candidate.Cores) {
		return nil, fmt.Errorf("missing native core at index %d", index)
	}
	name := candidate.Cores[index]
	if name == "_" || name == "init" || name == "main" || token.IsExported(name) {
		return nil, fmt.Errorf("expected a private native core function, got %q", name)
	}
	set := token.NewFileSet()
	file, err := goparser.ParseFile(set, "native.go", candidate.Source, goparser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parsing native candidate: %w", err)
	}
	var core *goast.FuncDecl
	for _, decl := range file.Decls {
		fn, ok := decl.(*goast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name.Name != name {
			continue
		}
		if core != nil {
			return nil, fmt.Errorf("duplicate native core %q", name)
		}
		core = fn
	}
	if core == nil || core.Body == nil {
		return nil, fmt.Errorf("missing native core function %q", name)
	}
	// Check the declaration alone so neither a wrapper dependency nor an
	// accidental reference to a driver import can supply the decision.
	file.Decls, file.Imports = []goast.Decl{core}, nil
	if _, err := new(gotypes.Config).Check("native", set, []*goast.File{file}, nil); err != nil {
		return nil, fmt.Errorf("checking isolated native core %q: %w", name, err)
	}
	f := set.File(core.Pos())
	return candidate.Source[f.Offset(core.Pos()):f.Offset(core.End())], nil
}

func nativeCoreProgram(stage native.Stage) (*types.Program, error) {
	file, err := parser.Parse(string(stage.Source))
	if err != nil {
		return nil, fmt.Errorf("parsing native stage: %w", err)
	}
	// The mirror preserves order but not source field spellings. Check these
	// before module qualification, rather than guessing Go capitalizations.
	var fields []string
	for _, decl := range file.Decls {
		if d, ok := decl.(*ast.TypeDecl); ok && d.Name == stage.Record && len(d.Ctors) == 1 {
			fields = d.Ctors[0].FieldNames
		}
	}
	if !slices.Equal(fields, stage.Axes) {
		return nil, fmt.Errorf("native stage axes do not match record %q in declaration order", stage.Record)
	}
	mods, err := modules.LoadStandalone(file)
	if err != nil {
		return nil, fmt.Errorf("loading native stage: %w", err)
	}
	if laws.HasSamples(mods) {
		return nil, fmt.Errorf("UNSUPPORTED: sample(N) is not a checked proof")
	}
	program, err := types.Check(mods)
	if err != nil {
		return nil, fmt.Errorf("type checking native stage: %w", err)
	}
	if failures := laws.CheckProgram(program); len(failures) != 0 {
		return nil, fmt.Errorf("checking native stage proofs: %w", failures[0])
	}
	return program, nil
}

func nativeCoreDriver(stage native.Stage, exports codegen.ExportTable, name string, core []byte, expected uint64) (string, error) {
	fn := exports.Functions[stage.Target]
	if !token.IsExported(fn) {
		return "", fmt.Errorf("UNSUPPORTED: no exported go4t function %q", stage.Target)
	}
	fields := exports.Records[stage.Record]
	if !token.IsExported(stage.Record) || len(fields) != len(stage.Axes) {
		return "", fmt.Errorf("UNSUPPORTED: expected exported record %q with %d fields", stage.Record, len(stage.Axes))
	}
	var b strings.Builder
	b.WriteString(driver.Head)
	b.WriteString("import \"github.com/reoring/go4t/verify/finite\"\n")
	b.Write(core)
	b.WriteString("\nfunc main() {\n report := finite.Compare(func(")
	for i, field := range fields {
		if !token.IsExported(field.Name) || field.Type != "bool" {
			return "", fmt.Errorf("UNSUPPORTED: expected exported bool field %s.%s", stage.Record, field.Name)
		}
		fmt.Fprintf(&b, "x%d bool,", i)
	}
	if stage.Result == "Bool" {
		if !slices.Equal(stage.Outcomes, []string{"false", "true"}) {
			return "", fmt.Errorf("native stage Bool outcomes must be false, true")
		}
		b.WriteString(") bool { return ")
	} else {
		b.WriteString(") string { switch ")
	}
	fmt.Fprintf(&b, "candidate.%s(candidate.%s{", fn, stage.Record)
	for i, field := range fields {
		fmt.Fprintf(&b, "%s:x%d,", field.Name, i)
	}
	b.WriteString("})")
	if stage.Result != "Bool" {
		variants := exports.Variants[stage.Result]
		if len(variants) == 0 || len(variants) != len(stage.Outcomes) {
			return "", fmt.Errorf("native stage outcomes do not match exported enum %q", stage.Result)
		}
		b.WriteString(" {\n")
		for i, v := range variants {
			if !v.Enum || !token.IsExported(v.Name) || v.Source != stage.Outcomes[i] {
				return "", fmt.Errorf("invalid native stage constructor %q for %s", stage.Outcomes[i], stage.Result)
			}
			fmt.Fprintf(&b, "case candidate.%s: return %q\n", v.Name, v.Source)
		}
		b.WriteString("}\npanic(\"invalid checked constructor\")\n")
	}
	fmt.Fprintf(&b, `}, %s, verify.Domain{Limit: %d})
 if err := finite.Encode(json.NewEncoder(os.Stdout), report); err != nil { panic(err) }
}
`, name, expected)
	return b.String(), nil
}
