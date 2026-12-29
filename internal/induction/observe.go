package induction

import (
	"context"
	"errors"
	"fmt"
	"go/token"
	"slices"
	"strings"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/internal/driver"
	engine "github.com/reoring/go4t/verify/induction"
)

// Observe executes the checked model once in a private module. Compilation is
// outside the shared selection, exploration and replay timeout.
func Observe(ctx context.Context, sys *System, pool []engine.Candidate, limits Limits) (engine.Observation, error) {
	return observeModel(ctx, sys, pool, limits, true)
}

func observeModel(ctx context.Context, sys *System, pool []engine.Candidate, limits Limits, withReach bool) (engine.Observation, error) {
	var o engine.Observation
	err := runModelDriver(ctx, sys, limits, &o, func(exports codegen.ExportTable) (string, error) {
		return observationDriver(sys, pool, exports, limits, withReach)
	})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return engine.Observation{Selection: engine.Selection{Bound: "diagnostic execution timeout"}}, nil
		}
		return engine.Observation{}, err
	}
	if err := validateObservation(sys, pool, limits, o, withReach); err != nil {
		return engine.Observation{}, fmt.Errorf("invalid induction evidence: %w", err)
	}
	// verify.Report omits empty slices on the wire. Restore the empty path
	// only after checking that it represents a replayed initial violation.
	if o.Initial != nil && o.Reachability != nil {
		o.Reachability.Events = []string{}
	}
	return o, nil
}

func runModelDriver(ctx context.Context, sys *System, limits Limits, result any, render func(codegen.ExportTable) (string, error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	module, err := driver.New()
	if err != nil {
		return err
	}
	defer module.Close()
	if err := module.CheckForeign(sys.Program); err != nil {
		return err
	}
	pkg, err := codegen.GeneratePackage(sys.Program, "candidate", module.Dir, codegen.Options{})
	if err != nil {
		return err
	}
	source, err := render(pkg.Exports)
	if err != nil {
		return err
	}
	if err := module.WritePackage("candidate", pkg.Sources); err != nil {
		return err
	}
	if err := module.Build(ctx, source); err != nil {
		return err
	}
	return module.RunJSON(ctx, limits.Timeout, nil, result)
}

func observationDriver(sys *System, pool []engine.Candidate, exports codegen.ExportTable, limits Limits, withReach bool) (string, error) {
	model, err := modelDriverPrefix(sys, pool, exports)
	if err != nil {
		return "", err
	}
	return model + fmt.Sprintf(` selected := engine.Select(m, %d)
 result := engine.Observation{Selection: selected}
 if %t { result = engine.Reach(m, selected, verify.Limits{States: %d, Depth: -1}) }
 if err := json.NewEncoder(os.Stdout).Encode(result); err != nil { panic(err) }
}
`, limits.Pairs, withReach, limits.States), nil
}

// Bind the typed state, exports and ordered alphabet once for every driver.
func modelDriverPrefix(sys *System, pool []engine.Candidate, exports codegen.ExportTable) (string, error) {
	// Unlike ExportVariant, ExportField has no Source member. Both the checked
	// constructor and the mirror table preserve declaration order.
	fields := exports.Records["State"]
	ctor := sys.Program.DataTypes["State"].Ctors[0]
	if sys.Program.ModuleNames[ctor.Name] != sys.Constructor || !slices.Equal(ctor.FieldNames, sys.Fields) || len(fields) != len(sys.Fields) {
		return "", errors.New("State mirror does not match the checked record")
	}
	names := make(map[string]string, len(fields))
	for i, f := range fields {
		if f.Type != "bool" || !exportedIdentifier(f.Name) {
			return "", fmt.Errorf("expected exported Bool field State.%s", sys.Fields[i])
		}
		names[sys.Fields[i]] = f.Name
	}
	events := exports.Variants["Event"]
	if len(events) != len(sys.Events) {
		return "", errors.New("Event mirror does not cover the checked alphabet")
	}
	var b strings.Builder
	b.WriteString(driver.Head)
	b.WriteString(`import engine "github.com/reoring/go4t/verify/induction"
func main() {
 m := engine.Model[candidate.State, candidate.Event]{
`)
	for _, fn := range []struct{ key, source string }{{"Initial", "initial"}, {"Step", "step"}, {"Safe", sys.Target}} {
		name := exports.Functions[fn.source]
		if !exportedIdentifier(name) {
			return "", fmt.Errorf("no exported go4t function %q", fn.source)
		}
		fmt.Fprintf(&b, " %s: candidate.%s,\n", fn.key, name)
	}
	fmt.Fprintf(&b, " Target: %q, EventNames: %#v, Events: []candidate.Event{", sys.Target, sys.Events)
	for i, e := range events {
		if !e.Enum || !exportedIdentifier(e.Name) || e.Source != sys.Events[i] {
			return "", fmt.Errorf("invalid Event mirror for constructor %q", sys.Events[i])
		}
		fmt.Fprintf(&b, "candidate.%s,", e.Name)
	}
	fmt.Fprintf(&b, "}, Width: %d,\n MakeState: func(bits []bool) candidate.State { return candidate.State{", len(fields))
	for i, f := range fields {
		fmt.Fprintf(&b, "%s:bits[%d],", f.Name, i)
	}
	b.WriteString("} },\n Describe: func(s candidate.State) engine.State { return engine.State{")
	for i, f := range fields {
		fmt.Fprintf(&b, "%q:s.%s,", sys.Fields[i], f.Name)
	}
	b.WriteString("} },\n IDs: []string{")
	for _, c := range pool {
		fmt.Fprintf(&b, "%q,", c.ID)
	}
	b.WriteString("},\n Predicates: []func(candidate.State) bool{\n")
	for _, c := range pool {
		if c.Function != "" {
			fn := exports.Functions[c.Function]
			if !exportedIdentifier(fn) || len(c.If) != 0 || c.Then != "" {
				return "", fmt.Errorf("invalid candidate function %q", c.Function)
			}
			fmt.Fprintf(&b, " candidate.%s,\n", fn)
			continue
		}
		var antecedents [2]string
		if len(c.If) < 1 || len(c.If) > len(antecedents) || names[c.Then] == "" {
			return "", fmt.Errorf("invalid candidate template %q", c.ID)
		}
		for i, field := range c.If {
			if names[field] == "" || field == c.Then || i > 0 && field == c.If[0] {
				return "", fmt.Errorf("invalid candidate field %q", field)
			}
			antecedents[i] = names[field]
		}
		mirror := engine.Candidate{If: antecedents[:len(c.If)], Then: names[c.Then]}
		fmt.Fprintf(&b, " func(s candidate.State) bool { return %s },\n", mirror.Expression("s"))
	}
	b.WriteString(" },\n }\n")
	return b.String(), nil
}

func exportedIdentifier(name string) bool { return token.IsIdentifier(name) && token.IsExported(name) }
