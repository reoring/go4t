package verification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify/abstraction"
)

// Parse the final formatted bytes in isolation. Resolve their public roles
// through the same source directives and typed mirrors as the original model.
func checkEmittedAbstraction(ctx context.Context, a abstraction.Artifact, source []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	file, err := parser.Parse(string(source))
	if err != nil {
		return err
	}
	file.Name = "abstract.gt"
	for _, d := range file.Decls {
		if f, ok := d.(*ast.FuncDecl); ok && f.Extern != nil {
			return fmt.Errorf("unexpected extern %s", f.Name)
		}
	}
	mods, err := modules.LoadStandalone(file)
	if err != nil {
		return err
	}
	prog, err := types.Check(mods)
	if err != nil {
		return err
	}
	if failures := laws.CheckProgram(prog); len(failures) != 0 {
		return failures[0]
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	p := a.Plan
	req := AbstractionRequest{Modules: mods, Program: prog}
	if p.Name != "" {
		req.Request.Plan.Name = p.Name
	} else {
		req.Request.Plan = abstraction.Plan{Invariants: p.Invariants, Progress: p.Progress, Conformance: p.Conformance}
	}
	bound, err := resolveAbstraction(req)
	if err != nil {
		var problem *types.Error
		if errors.As(err, &problem) && laws.IsFuelFailure(problem) {
			return fmt.Errorf("%w: %w", abstraction.ErrLimit, err)
		}
		return err
	}
	if p.Progress != "" && len(p.Candidates) == 0 {
		// The source reader resolves implicit candidates in alphabet order.
		implicit := progressPlan{Events: a.Quotient.Events}
		implicit.Declared.Weak = slices.Clone(p.Fairness.Weak)
		implicit.Declared.Strong = slices.Clone(p.Fairness.Strong)
		if err := implicit.orderActions(); err != nil {
			return err
		}
		p.Candidates = implicit.Candidates
	}
	// Compare declared domains too: unreachable observation values, unused
	// effects and fairness choices cannot be recovered by executing edges.
	if !slices.Equal(bound.Events, a.Quotient.Events) || !slices.Equal(bound.Invariants, p.Invariants) ||
		bound.Progress != p.Progress || bound.Conformance != p.Conformance || bound.Cost != p.Cost ||
		!slices.Equal(bound.Effects, p.Effects) || !slices.Equal(bound.Reads, p.Reads) ||
		!slices.Equal(bound.Fairness.Weak, p.Fairness.Weak) || !slices.Equal(bound.Fairness.Strong, p.Fairness.Strong) ||
		!slices.Equal(bound.Candidates, p.Candidates) ||
		!slices.EqualFunc(bound.Fields, p.Fields, func(x, y abstraction.Field) bool {
			return x.Name == y.Name && slices.Equal(x.Values, y.Values)
		}) {
		return errors.New("emitted declarations differ from the preservation contract")
	}
	module, err := driver.New()
	if err != nil {
		return err
	}
	defer module.Close()
	generated, err := generate(module, prog)
	if err != nil {
		return err
	}
	states := generated.Exports.Variants["State"]
	if len(states) == 0 || len(states) != len(a.Quotient.Rows) || !states[0].Enum {
		return errors.New("expected one State constructor per class")
	}
	prefix, err := abstractionBindings(generated.Exports, bound)
	if err != nil {
		return err
	}
	if err := module.Build(ctx, prefix+abstractionEmitComparison); err != nil {
		return err
	}
	input, err := json.Marshal(a.Quotient)
	if err != nil {
		return err
	}
	var report struct {
		Mismatch     string
		Class, Event int
	}
	if err := module.RunJSON(ctx, math.MaxInt64, input, &report); err != nil {
		return err
	}
	if report.Mismatch != "" {
		return fmt.Errorf("emitted %s mismatch at class %d, event %d", report.Mismatch, report.Class, report.Event)
	}
	if report.Class != len(states) || report.Event != len(bound.Events) {
		return errors.New("incomplete emitted model comparison")
	}
	return ctx.Err()
}

// SPEC §8.7 assigns zero-based ordinals to nullary mirrors in declaration
// order. Compare those exact classes, not just a reachable isomorphic graph.
// Only the first discrepancy (or the completed dimensions) crosses back.
const abstractionEmitComparison = `
 var want a.Graph
 if err := json.NewDecoder(os.Stdin).Decode(&want); err != nil { panic(err) }
 type comparison struct { Mismatch string; Class, Event int }
 compare := func() comparison {
  if m.Initial != state(0) { return comparison{"initial", 0, -1} }
  for j, name := range want.Events {
   if events[j].String() != name { return comparison{"alphabet", 0, j} }
  }
  for i, row := range want.Rows {
   s := state(i)
   if !m.Label(s).Equal(row.Label) { return comparison{"state label", i, -1} }
   for j := range want.Events {
    edge, ok := row.Edge(j)
    if (m.Allowed == nil || m.Allowed(s, j)) != ok { return comparison{"allowedness", i, j} }
    next := m.Step(s, j)
    if !ok {
     if next != s { return comparison{"refused step", i, j} }
     continue
    }
    if int(next) != edge.To { return comparison{"step", i, j} }
    var output a.TransitionOutput
    if m.Output != nil { output = m.Output(s, j, next) }
    if invalidCost || ctx.Err() != nil || !output.Equal(edge.TransitionOutput) {
     return comparison{"output", i, j}
    }
   }
  }
  return comparison{"", len(want.Rows), len(want.Events)}
 }
 if err := json.NewEncoder(os.Stdout).Encode(compare()); err != nil { panic(err) }
}
`
