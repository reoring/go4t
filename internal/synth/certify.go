package synth

import (
	"errors"
	"fmt"
	"slices"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/parser"
)

// An attempt owns its proof budget and scripts. Independent obligations are
// deliberately absent when we rank bodies and certify the chosen definition.
type attempt struct {
	emitter
	decisionPlan
	generated map[string]*ast.ProofDecl
}

func definitionsOnly(t *Table) *Table {
	if len(t.obligations) == 0 {
		return t
	}
	def, file := *t, *t.File
	file.Decls = make([]ast.Decl, 0, len(t.File.Decls)-len(t.obligations))
	for _, decl := range t.File.Decls {
		switch d := decl.(type) {
		case *ast.LawDecl:
			if t.obligations[d.Name] {
				continue
			}
		case *ast.ProofDecl:
			if t.obligations[d.Name] {
				continue
			}
		}
		file.Decls = append(file.Decls, decl)
	}
	// Comments are anchored against the complete input on the final render.
	file.Comments = nil
	def.File, def.obligations, def.claims = &file, nil, nil
	return &def
}

func prepare(t *Table, plan decisionPlan, planned bool) (*attempt, error) {
	a := &attempt{decisionPlan: plan, emitter: emitter{Table: t, remaining: maxNodes - 1, planned: planned}}
	if t.rules != nil {
		a.remaining -= t.rules.nodes
	}
	if a.remaining < 1 {
		return nil, nodeLimit(t.Target)
	}
	if a.Root == nil {
		body, err := a.decision(t.Axes, t.Results)
		if err != nil {
			return nil, err
		}
		a.Root = body
	} else {
		ast.Walk(a.Root, func(ast.Node) { a.remaining-- })
		if a.remaining < 0 {
			return nil, nodeLimit(t.Target)
		}
	}
	missing := missingProofs(t.File)
	a.generated = make(map[string]*ast.ProofDecl, len(missing))
	for _, d := range t.File.Decls {
		if law, ok := d.(*ast.LawDecl); ok && missing[law.Name] {
			proof, err := a.proof(law, a.Root)
			if err != nil {
				return nil, t.rules.explain(t.File, err, law)
			}
			a.generated[law.Name] = proof
		}
	}
	return a, nil
}

func emittedBody(source []byte, target string) (ast.Expr, error) {
	file, err := parser.Parse(string(source))
	if err != nil {
		return nil, err
	}
	for _, d := range file.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name == target && fn.Body != nil && len(fn.Body.Stmts) == 0 {
			return fn.Body.Result, nil
		}
	}
	return nil, fmt.Errorf("UNKNOWN: missing decision body for %s", target)
}

func failedPhase(phase string, err error) *Failure {
	var failure *Failure
	if errors.As(err, &failure) {
		return failure
	}
	return &Failure{Phase: phase, Outcome: "UNKNOWN", Err: err}
}

// EmitWithPlan checks the bytes to be published. The second shape, if any,
// is eligible only for a generated defining proof that runs out of fuel.
func EmitWithPlan(t *Table, auto bool) ([]byte, Evidence, error) {
	var evidence Evidence
	defs := definitionsOnly(t)
	plans := []decisionPlan{{}}
	if auto {
		var err error
		plans, err = planChoices(defs)
		if err != nil {
			return nil, evidence, failedPhase("planning", err)
		}
	}
	var choices []*attempt
	var rejected error
	for _, plan := range plans {
		if auto {
			if err := validateDecision(defs, plan.Root, &plan.Report); err != nil {
				return nil, evidence, failedPhase("planning", err)
			}
		}
		a, err := prepare(defs, plan, auto || len(t.obligations) != 0)
		if err != nil {
			rejected = err
			continue
		}
		choices = append(choices, a)
	}
	if len(choices) == 0 {
		if rejected == nil {
			rejected = fmt.Errorf("UNKNOWN: no eligible decision plan")
		}
		if auto || len(t.obligations) != 0 {
			rejected = failedPhase("proof", rejected)
		}
		return nil, evidence, rejected
	}
	// The planner supplies flat first, so an equal combined size keeps it.
	if len(choices) == 2 && choices[1].remaining > choices[0].remaining {
		choices[0], choices[1] = choices[1], choices[0]
	}
	var attempts []string
	for i, a := range choices {
		if auto {
			attempts = append(attempts, a.Report.Shape)
			a.Report.Attempts = attempts
			a.Report.Nodes = maxNodes - a.remaining
			if i != 0 {
				a.Report.Reason = "alternative after generated proof fuel exhaustion"
			} else if a.Report.Shape == "flat" && len(choices) == 2 {
				a.Report.Reason = "flat body and defining proofs are no larger"
			} else if rejected != nil {
				a.Report.Reason = "alternative exceeded generation budget"
			}
			evidence.Plan = &a.Report
		}
		frozen := render(defs, a.Root, a.generated)
		if err := checkCandidate(defs.File, frozen, defs.rules); err != nil {
			if i+1 < len(choices) && generatedFuelFailure(err, frozen, defs.File) {
				continue
			}
			if auto || len(t.obligations) != 0 {
				err = failedPhase("proof", err)
			}
			return nil, evidence, err
		}
		if auto || len(t.obligations) != 0 {
			root, err := emittedBody(frozen, t.Target.Name)
			if err != nil {
				return nil, evidence, failedPhase("proof", err)
			}
			// Validate the whole frozen tree once, even without planning.
			// All claims use this reader, never a planner's abbreviated table.
			reader, err := checkedDecision(defs, root, evidence.Plan)
			if err != nil {
				phase := "proof"
				if auto {
					phase = "planning"
				}
				return nil, evidence, failedPhase(phase, err)
			}
			if len(t.obligations) != 0 {
				out, err := a.checkObligations(t, reader, frozen, &evidence)
				if err != nil {
					failure := failedPhase("obligations", err)
					failure.Defined = true
					return nil, evidence, failure
				}
				return out, evidence, nil
			}
		}
		return frozen, evidence, nil
	}
	panic("unreachable: last proof attempt cannot retry")
}

func (a *attempt) checkObligations(t *Table, reader *decisionReader, frozen []byte, evidence *Evidence) ([]byte, error) {
	authored := make(map[string]*ast.ProofDecl)
	for _, d := range t.File.Decls {
		if p, ok := d.(*ast.ProofDecl); ok && t.obligations[p.Name] {
			authored[p.Name] = p
		}
	}
	evidence.Obligations = make([]ObligationReport, 0, len(t.obligations))
	for _, d := range t.File.Decls {
		law, ok := d.(*ast.LawDecl)
		if !ok || !t.obligations[law.Name] {
			continue
		}
		evidence.Obligations = append(evidence.Obligations, ObligationReport{Name: law.Name, Status: "UNKNOWN", Proof: "generated"})
		r := &evidence.Obligations[len(evidence.Obligations)-1]
		p := authored[law.Name]
		if p != nil {
			r.Proof = "authored"
			ast.Walk(p, func(n ast.Node) {
				if rw, ok := n.(*ast.TRewrite); ok && !slices.Contains(r.Dependencies, rw.Law.Name) {
					r.Dependencies = append(r.Dependencies, rw.Law.Name)
				}
			})
		}
		plan := t.claims[law]
		var proof *ast.ProofDecl
		var err error
		if len(plan.updates) != 0 {
			proof, err = a.relationProof(t, reader, law, plan, r, p == nil)
		} else {
			err = reader.inspectClaim(t, law, r)
			if err == nil && p == nil {
				pinned := make(map[string]bool)
				for _, axis := range t.Axes {
					if plan.guard.fixed&axis.Stride != 0 {
						pinned[axis.Field] = plan.guard.positive&axis.Stride != 0
					}
				}
				proof, err = a.proofWithPins(law, reader.root, pinned)
			}
		}
		if err != nil {
			var failure *Failure
			if errors.As(err, &failure) {
				r.Status = failure.Outcome
				return nil, err
			}
			return nil, fmt.Errorf("invariant %s: %w", law.Name, err)
		}
		if p == nil {
			a.generated[law.Name] = proof
		}
	}
	final := render(t, a.Root, a.generated)
	if err := checkFrozen(frozen, final, t.obligations); err != nil {
		return nil, err
	}
	if err := checkCandidate(t.File, final, t.rules); err != nil {
		return nil, err
	}
	for i := range evidence.Obligations {
		evidence.Obligations[i].Status = "PROVED"
	}
	if evidence.Plan != nil {
		evidence.Plan.Nodes = maxNodes - a.remaining
	}
	return final, nil
}
