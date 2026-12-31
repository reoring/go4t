package verification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/mutation"
)

// DiagnosisRequest follows the ordinary, independent mutation gate. Site is
// the event constructor of the single validated, direct step arm. Events and
// Failure are either both absent (survivor) or the exact caught witness.
type DiagnosisRequest struct {
	Baseline, Variant *types.Program
	Trial             mutation.Mutation
	Site              string
	Properties        []string
	Events            []string
	Failure           verify.FailureID
	Limits            verify.Limits
	Guide             bool
}

type MutationDiagnosis struct {
	mutation.Analysis
	Site           string   `json:"site,omitempty"`
	Protocol       string   `json:"protocol,omitempty"`
	Properties     []string `json:"properties,omitempty"`
	Boundary       string   `json:"boundary,omitempty"`
	ObservedFields []string `json:"observed_fields,omitempty"`
}

// DiagnoseMutation executes both checked candidates together. Neither the
// plan's replacement text nor a witness is ever driver source. The boundary
// here is only the model State delivered to the invariant, not an external
// system or a separate implementation's visible effects.
func DiagnoseMutation(ctx context.Context, req DiagnosisRequest) (MutationDiagnosis, error) {
	var d MutationDiagnosis
	if req.Limits.States <= 0 || req.Limits.Timeout <= 0 || len(req.Properties) == 0 ||
		(len(req.Events) != 0) != req.Failure.Valid() {
		return d, errors.New("incomplete paired mutation request")
	}
	fields, err := diagnosisFields(req.Baseline, req.Properties, len(req.Events) != 0)
	if err != nil {
		return d, err
	}
	mod, err := driver.New()
	if err != nil {
		return d, err
	}
	defer mod.Close()
	base, err := generate(mod, req.Baseline)
	if err != nil {
		return d, err
	}
	if err := mod.CheckForeign(req.Variant); err != nil {
		return d, err
	}
	variant, err := codegen.GeneratePackage(req.Variant, "variant", mod.Dir, codegen.Options{})
	if err != nil {
		return d, err
	}
	if err := mod.WritePackage("variant", variant.Sources); err != nil {
		return d, err
	}
	source, err := diagnosisDriver(base.Exports, variant.Exports, req, fields)
	if err != nil {
		return d, err
	}
	if err := mod.Build(ctx, source); err != nil {
		return d, err
	}
	input, err := json.Marshal(mutation.ProbeRequest{
		Trial: req.Trial, Events: req.Events, Failure: req.Failure, Guide: req.Guide,
	})
	if err != nil {
		return d, err
	}
	if err := mod.RunJSON(ctx, req.Limits.Timeout, input, &d); err != nil {
		return d, err
	}
	switch d.Status {
	case mutation.Unknown:
		if !req.Guide || d.Reason == "" || len(d.Events) != 0 || len(d.Probes) != 0 {
			return d, errors.New("incomplete or inconsistent paired execution")
		}
	case mutation.NotInfected, mutation.MissingProperty, mutation.NotObserved, mutation.Detected:
		if d.At < 0 || d.At >= len(d.Events) || d.Events[d.At] != req.Site || (d.Status == mutation.Detected) != req.Failure.Valid() ||
			req.Failure.Valid() && !slices.Equal(req.Events, d.Events) {
			return d, errors.New("paired execution did not reproduce the mutation comparison")
		}
		if req.Guide {
			if len(d.Probes) == 0 {
				return d, errors.New("missing guided probe")
			}
			last := d.Probes[len(d.Probes)-1]
			if last.Status != d.Status || last.At != d.At || last.Branch != req.Site || !slices.Equal(last.Events, d.Events) {
				return d, errors.New("guided probe does not match the diagnosis")
			}
		}
	default:
		return d, errors.New("unexpected direct-arm diagnosis")
	}
	d.Site, d.Protocol, d.Properties = req.Site, req.Trial.Protocol, req.Properties
	d.Boundary = "model.State"
	for _, field := range fields {
		if field.read {
			d.ObservedFields = append(d.ObservedFields, field.name)
		}
	}
	return d, nil
}

type diagnosisField struct {
	name string
	read bool
}

// Only claim reads forced by the executed expression. In particular, every
// conjunct of a passing conjunction ran; a static walk of a branch, helper or
// possibly short-circuited operand would not establish that it ran.
func diagnosisFields(p *types.Program, properties []string, failing bool) ([]diagnosisField, error) {
	owner := p.Modules[len(p.Modules)-1].Path
	funcs := make(map[string]*types.FuncInfo)
	for id, f := range p.Funcs {
		if p.Owners[id] == owner {
			funcs[p.ModuleNames[id]] = f
		}
	}
	state := conformanceData(p, funcs["initial"].Scheme.Type.Ret)
	if state == nil || p.ModuleNames[state.Name] != "State" || len(state.Ctors) != 1 || len(state.Ctors[0].FieldNames) == 0 {
		return nil, errors.New("diagnosis requires a flat State record")
	}
	fields := make([]diagnosisField, len(state.Ctors[0].FieldNames))
	for i, name := range state.Ctors[0].FieldNames {
		fields[i].name = name
	}
	for _, name := range properties {
		fn := funcs[name].Decl
		if len(fn.Body.Stmts) != 0 || !collectDiagnosisFields(fn.Body.Result, fn.Params[0].Name, state.Ctors[0], fields, !failing) {
			return nil, fmt.Errorf("cannot establish exact State reads for %s", name)
		}
	}
	return fields, nil
}

func collectDiagnosisFields(expr ast.Expr, param string, state *types.Ctor, fields []diagnosisField, passed bool) bool {
	switch e := expr.(type) {
	case *ast.IntLit, *ast.StringLit, *ast.BoolLit:
		return true
	case *ast.Field:
		id, ok := e.X.(*ast.Ident)
		a := types.AnnOf(e)
		if !ok || id.Name != param || types.AnnOf(id).Ref != types.RefLocal || a.Ctor != state {
			return false
		}
		fields[a.FieldIndex].read = true
		return true
	case *ast.Unary:
		return collectDiagnosisFields(e.X, param, state, fields, false)
	case *ast.Binary:
		if e.Op == "||" || e.Op == "&&" && !passed {
			return false
		}
		conjunction := e.Op == "&&"
		return collectDiagnosisFields(e.L, param, state, fields, conjunction) && collectDiagnosisFields(e.R, param, state, fields, conjunction)
	}
	return false
}
