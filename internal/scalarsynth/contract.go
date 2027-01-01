// Package scalarsynth selects and certifies one total scalar function. It
// neither publishes files nor extends the proof rules of ordinary go4t.
package scalarsynth

import (
	"context"
	"fmt"
	"time"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/symbolic"
	"github.com/reoring/go4t/internal/synth"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/smt"
)

const (
	bv           = "(_ BitVec 64)"
	MaxDepth     = 3
	MaxRows      = 64
	QueryTimeout = 5 * time.Second
	diagonal     = "(=> (= x0 x1) (= x2 x3))"
	symmetric    = "(= x2 x3)"
)

type expr = symbolic.Expr

// Result is returned only after checking the original statements, the
// independent requirements and the exact serialized implementation.
type Result struct {
	Source, IR []byte
	Spec       []byte // absent if no equivalent pointwise definition was derived
	Checks     []Obligation
}

// Obligation records a discharged SMT refutation, not a native proof rule.
type Obligation struct {
	Kind, Subject string
	Premises      []string
	Formula       verify.Formula
}

// No proof script or independent check is visible to the learner.
type request struct {
	definitions contract
	chooseAny   bool
	invariants  []fact
	proofs      []*ast.ProofDecl
}

type contract struct {
	ctx       context.Context
	pkg, name string
	args      []string
	result    string // i64 or bool
	target    *ast.FuncDecl
	facts     []fact
	law       string // conjunction of pointwise relations in x0..xn-1 and y
	swap      bool
}

type fact struct {
	law      *ast.LawDecl // original unqualified law; spec result expanded to a target call
	order    []string     // call arguments in input order, nil only for an argument-swap law
	relation string       // pointwise relation in y, or symmetric for swap
}

func (c contract) holds(value string) string {
	return "(let ((y " + value + ")) " + c.law + ")"
}

func bothOrders(relation string) string {
	return "(and (let ((y x2)) " + relation + ") (let ((x0 x1) (x1 x0) (y x3)) " + relation + "))"
}

func violatesTerm(v, goal string) string {
	return "(let ((x2 " + v + ") (x3 (let ((x0 x1) (x1 x0)) " + v + "))) (not " + goal + "))"
}

func bits(n int64) string { return fmt.Sprintf("#x%016x", uint64(n)) }

func scalar(t ast.Type) string {
	if n, ok := t.(*ast.TypeName); ok && len(n.Args) == 0 {
		return n.Name
	}
	return ""
}

func failure(phase, outcome, reason string, args ...any) error {
	return &synth.Failure{Phase: phase, Outcome: outcome, Defined: phase == "obligations",
		Err: fmt.Errorf("%s: %w", outcome, fmt.Errorf(reason, args...))}
}

func (c contract) formula(outputs int, condition string) verify.Formula {
	sorts := make([]string, len(c.args)+outputs)
	for i := range sorts {
		sorts[i] = bv
		if i >= len(c.args) && c.result == "bool" {
			sorts[i] = "Bool"
		}
	}
	return verify.Formula{Sorts: sorts, Difference: condition}
}

func (c contract) solve(f verify.Formula) smt.Result {
	ctx, cancel := context.WithTimeout(c.ctx, QueryTimeout)
	defer cancel()
	return smt.Solve(ctx, f)
}

func query(c contract, outputs int, condition string) smt.Result {
	return c.solve(c.formula(outputs, condition))
}

// refute records the exact formula only if its negated claim was UNSAT.
// A SAT model is a candidate witness, never an executable counterexample.
func (c contract) refute(checks *[]Obligation, kind, subject string, outputs int, condition string, premises ...string) smt.Result {
	f := c.formula(outputs, condition)
	r := c.solve(f)
	if r.Status == smt.UNSAT {
		*checks = append(*checks, Obligation{Kind: kind, Subject: subject, Premises: premises, Formula: f})
	}
	return r
}
