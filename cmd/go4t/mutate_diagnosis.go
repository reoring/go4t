package main

import (
	"context"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify/mutation"
)

func (edit mutationEdit) diagnose(ctx context.Context, base, variant mutationModel, result mutationResult, scope mutationScope) *verification.MutationDiagnosis {
	unknown := func(reason string) *verification.MutationDiagnosis {
		return &verification.MutationDiagnosis{Analysis: mutation.Analysis{Status: mutation.Unknown, Reason: reason}}
	}
	if result.Outcome != mutation.Survived && result.Outcome != mutation.Caught {
		return unknown("comparison did not establish survival or detection: " + string(result.Outcome))
	}
	// rewrite has already required exactly one match inside the step body,
	// and checked the boundaries, dependencies and types of the replacement.
	start := strings.Index(base.source, edit.From)
	site := base.editedArm(start, start+len(edit.From))
	if site == "" || variant.editedArm(start, start+len(*edit.To)) != site {
		return unknown("expected a single direct, unguarded event arm or its result in both step functions")
	}
	req := verification.DiagnosisRequest{
		Baseline: base.program, Variant: variant.program, Limits: scope.limits, Site: site, Guide: scope.guide,
		Trial: mutation.Mutation{Name: edit.Name, Baseline: base.subject, Variant: variant.subject},
	}
	for _, property := range edit.Expect {
		req.Trial.Expected = append(req.Trial.Expected, mutationFailure(property))
	}
	// A detection must replay the actual expected counterexample. For a
	// survivor, measure the joint read projection of all passing properties.
	pins := []string{"go4t-mutate-diagnosis-v1", edit.Name, site}
	if scope.guide {
		pins = []string{"go4t-mutate-guide-v1", edit.Name, site, base.subject, variant.subject}
	}
	for _, check := range result.Checks {
		if check.Outcome != result.Outcome {
			continue
		}
		pins = append(pins, check.Assessment.Protocol)
		req.Properties = append(req.Properties, check.Property)
		if result.Outcome == mutation.Caught {
			if len(check.Report.Events) == 0 {
				return unknown("no transition in the counterexample")
			}
			req.Events = check.Report.Events
			req.Failure = check.Assessment.Failure
			break
		}
	}
	req.Trial.Protocol = contract.Fingerprint(pins...)
	d, err := verification.DiagnoseMutation(ctx, req)
	if err != nil {
		return unknown(err.Error())
	}
	return &d
}

// An event identifies an executed site only for a direct, total dispatch on
// the actual event parameter. A guard, wildcard, or inner edit may not run.
func (m mutationModel) editedArm(start, end int) string {
	p := m.program
	owner := p.Modules[len(p.Modules)-1].Path
	for id, f := range p.Funcs {
		if p.Owners[id] != owner || p.ModuleNames[id] != "step" {
			continue
		}
		body := f.Decl.Body
		match, ok := body.Result.(*ast.Match)
		if !ok || len(body.Stmts) != 0 || match.SourceArms != nil {
			return ""
		}
		e, ok := match.Scrut.(*ast.Ident)
		if !ok || types.AnnOf(e).Ref != types.RefLocal || e.Name != f.Decl.Params[1].Name {
			return ""
		}
		var site string
		for _, arm := range match.Arms {
			pat, ok := arm.Pat.(*ast.PCtor)
			if !ok || len(pat.Args) != 0 || arm.Guard != nil {
				return ""
			}
			if mutationOffset(m.source, arm.End) == end && (mutationOffset(m.source, arm.Pos) == start || mutationOffset(m.source, arm.Body.GetPos()) == start) {
				site = p.ModuleNames[pat.Name]
			}
		}
		return site
	}
	return ""
}
