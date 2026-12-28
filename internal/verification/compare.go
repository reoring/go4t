// Package verification plans checks and interprets executable evidence.
// The caller owns diagnostics, user files and the final exit status.
package verification

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/extract"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/gosem"
	"github.com/reoring/go4t/verify/smt"
)

// Comparison applies to one Go function, or to each matching revision change.
type Comparison struct {
	Function string
	Engine   string
	Domain   verify.Domain
	Timeout  time.Duration
}

type CompareRequest struct {
	Comparison
	Against   string
	Program   *types.Program
	Candidate string
}

func Compare(ctx context.Context, req CompareRequest) (verify.Report, error) {
	module, err := driver.New()
	if err != nil {
		return verify.Report{}, err
	}
	defer module.Close()
	generated, err := generate(module, req.Program)
	if err != nil {
		return verify.Report{}, err
	}
	name, err := generated.Exports.Function(req.Candidate)
	if err != nil {
		return verify.Report{}, err
	}
	var session extract.Session
	mode := against
	if len(generated.Exports.Variants) != 0 {
		mode = directMirror
	}
	original, err := stageGo(module, &session, "original", req.Against, req.Function, mode)
	if err != nil {
		return verify.Report{}, err
	}
	pair := comparisonPair{
		original: original.files, candidate: generated.Sources, right: name, entry: name,
		variants: generated.Exports.Variants, structs: original.structs,
	}
	return req.Comparison.run(ctx, module, pair)
}

func generate(module *driver.Module, program *types.Program) (codegen.GeneratedPackage, error) {
	if err := module.CheckForeign(program); err != nil {
		return codegen.GeneratedPackage{}, err
	}
	generated, err := codegen.GeneratePackage(program, "candidate", module.Dir, codegen.Options{})
	if err != nil {
		return codegen.GeneratedPackage{}, err
	}
	return generated, module.WritePackage("candidate", generated.Sources)
}

type comparisonPair struct {
	original, candidate map[string][]byte
	right               string // actual function translated by gosem
	entry               string // public wrapper for executable replay
	variants            map[string][]codegen.ExportVariant
	structs             map[string]bool
}

// Auto chooses the engine once, before execution. A solver failure is not a
// reason to fall back to testing. Keep the resolved engine for revision JSON.
func (c *Comparison) run(ctx context.Context, module *driver.Module, pair comparisonPair) (verify.Report, error) {
	var formula verify.Formula
	var translationErr error
	switch c.Engine {
	case "auto":
		c.Engine = "finite"
		if _, err := exec.LookPath("z3"); err == nil && c.Domain.Ints == nil && c.Domain.Strings == nil {
			if f, err := gosem.Difference(pair.original, pair.candidate, c.Function, pair.right); err == nil {
				c.Engine, formula = "smt", f
			}
		}
	case "smt":
		formula, translationErr = gosem.Difference(pair.original, pair.candidate, c.Function, pair.right)
	case "finite":
	default:
		return verify.Report{}, fmt.Errorf("unknown verification engine %q", c.Engine)
	}
	if err := module.Build(ctx, pair.source(c.Engine)); err != nil {
		return verify.Report{}, err
	}
	if c.Engine == "finite" {
		data, err := json.Marshal(c.Domain)
		if err != nil {
			return verify.Report{}, err
		}
		return module.Run(ctx, c.Timeout, data)
	}
	if translationErr != nil {
		return verify.Report{Verdict: verify.Unsupported, Reason: translationErr.Error()}, nil
	}
	solverCtx, cancel := context.WithTimeout(ctx, c.Timeout)
	result := smt.Solve(solverCtx, formula)
	cancel()
	switch result.Status {
	case smt.UNSAT:
		return verify.Report{Verdict: verify.Proved}, nil
	case smt.SAT:
		args := make([]string, len(result.Model))
		for i, value := range result.Model {
			args[i] = fmt.Sprint(value)
		}
		replay, err := module.Run(ctx, c.Timeout, nil, args...)
		if err != nil || replay.Verdict == verify.Counterexample || replay.Verdict == verify.Bounded {
			return replay, err
		}
		return verify.Report{Verdict: verify.Unknown, Reason: "solver witness did not reproduce"}, nil
	default:
		return verify.Report{Verdict: verify.Unknown, Reason: result.Reason}, nil
	}
}

func (p comparisonPair) source(engine string) string {
	var b strings.Builder
	b.WriteString(driver.Head)
	b.WriteString(`import original "go4trun/original"
import "github.com/reoring/go4t/verify/finite"
`)
	if engine == "smt" {
		fmt.Fprintf(&b, `import "strconv"
func main() {
 var inputs []any
 for _, s := range os.Args[1:] {
  if s == "true" || s == "false" { inputs = append(inputs,s == "true") } else {
   n, err := strconv.ParseInt(s,10,64); if err != nil { panic(err) }; inputs = append(inputs,n)
  }
 }
 var result verify.Report = finite.Replay(original.Go4tReference,candidate.%s,inputs)
`, p.entry)
	} else {
		b.WriteString(`func main() {
 var domain verify.Domain
 if err := json.NewDecoder(os.Stdin).Decode(&domain); err != nil { panic(err) }
 domain.Variants = map[string][]any{
`)
		keys := make([]string, 0, len(p.variants))
		for key := range p.variants {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			ctors := p.variants[key]
			writeVariants(&b, key, "candidate.", ctors)
			// Distinct sealed interfaces require their own constructor values.
			if !ctors[0].Enum && !slices.ContainsFunc(ctors, func(c codegen.ExportVariant) bool { return !p.structs[c.Name] }) {
				writeVariants(&b, "original."+key, "original.", ctors)
			}
		}
		fmt.Fprintf(&b, "}\nresult := finite.Compare(original.Go4tReference,candidate.%s,domain)\n", p.entry)
	}
	b.WriteString("if err := finite.Encode(json.NewEncoder(os.Stdout),result); err != nil { panic(err) }\n}\n")
	return b.String()
}

func writeVariants(b *strings.Builder, key, prefix string, ctors []codegen.ExportVariant) {
	fmt.Fprintf(b, "%q: {", key)
	for _, ctor := range ctors {
		b.WriteString(prefix)
		b.WriteString(ctor.Name)
		if !ctor.Enum {
			b.WriteString("{}")
		}
		b.WriteByte(',')
	}
	b.WriteString("},\n")
}
