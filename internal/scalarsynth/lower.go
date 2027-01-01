package scalarsynth

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/synth"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify/smt"
)

// Expression IR v2 has a narrower identifier alphabet than go4t source.
var portable = regexp.MustCompile(`^[a-z][a-zA-Z0-9]*$`)

func lowerInput(ctx context.Context, in *synth.Input) (request, error) {
	fn := in.Target
	entry := in.Entry()
	for _, comment := range entry.Comments {
		if strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(comment.Text, "//")), "go4t:") {
			return request{}, failure("input", "UNSUPPORTED", "%s: scalar synthesis does not accept native directives", comment.Pos)
		}
	}
	c := contract{ctx: ctx, pkg: entry.Package, name: fn.Name, target: fn}
	if !portable.MatchString(fn.Name) || len(fn.Params) < 1 || len(fn.Params) > 3 {
		return request{}, failure("input", "UNSUPPORTED", "%s: expected a portable function with 1..3 arguments", fn.Pos)
	}
	for _, p := range fn.Params {
		if scalar(p.Type) != "Int" || !portable.MatchString(p.Name) || p.Name == fn.Name {
			return request{}, failure("input", "UNSUPPORTED", "%s: expected an unshadowed Int argument with a portable name", p.Pos)
		}
		c.args = append(c.args, p.Name)
	}
	switch scalar(fn.Ret) {
	case "Int":
		c.result = "i64"
	case "Bool":
		c.result = "bool"
	default:
		return request{}, failure("input", "UNSUPPORTED", "%s: expected Int or Bool result", fn.Ret.GetPos())
	}
	for _, decl := range entry.Decls {
		switch d := decl.(type) {
		case *ast.LawDecl, *ast.ProofDecl:
			continue
		case *ast.FuncDecl:
			if d.Body == nil && d.Extern == nil {
				continue
			}
		}
		return request{}, failure("input", "UNSUPPORTED", "%s: only the scalar target, requirements and proofs are allowed", decl.GetPos())
	}
	r := request{chooseAny: in.ChooseAny, proofs: in.Proofs}
	var relations []string
	for _, condition := range in.Conditions {
		f, err := c.lower(condition)
		if err != nil {
			return request{}, err
		}
		if condition.Independent {
			r.invariants = append(r.invariants, f)
			continue
		}
		c.facts = append(c.facts, f)
		if f.order == nil {
			c.swap = true
		} else {
			relations = append(relations, f.relation)
		}
	}
	c.law = "true"
	if len(relations) > 0 {
		c.law = "(and " + strings.Join(relations, " ") + ")"
	}
	r.definitions = c
	return r, nil
}

// Only the emitted ordinary program needs calls in place of result. The
// constraint is translated directly from the typed predicate, not this copy.
func expandClause(law *ast.LawDecl, name string) *ast.LawDecl {
	out := *law
	out.Params = law.Params[:len(law.Params)-1]
	args := make([]ast.Expr, len(out.Params))
	for i, p := range out.Params {
		args[i] = &ast.Ident{Name: p.Name}
	}
	out.LHS = mapScalar(law.LHS, func(x ast.Expr) ast.Expr {
		if id, ok := x.(*ast.Ident); ok && id.Name == "result" {
			return &ast.Call{ExprBase: id.ExprBase, Fn: &ast.Ident{Name: name}, Args: args}
		}
		return x
	})
	// An outer equality is parsed as an equation, not a Bool predicate.
	if eq, ok := out.LHS.(*ast.Binary); ok && eq.Op == "==" {
		out.Predicate, out.LHS, out.RHS = false, eq.L, eq.R
	}
	return &out
}

func (c contract) lower(condition synth.Condition) (fact, error) {
	law, original := condition.Law, condition.Original
	clause := condition.Clause != nil
	if clause {
		original = expandClause(original, c.name)
	}
	if len(original.TParams) != 0 || len(original.Params) != len(c.args) {
		return fact{}, failure("input", "UNSUPPORTED", "%s: quantify over exactly the target inputs", law.Pos)
	}
	binders := make([]string, len(original.Params))
	for i, p := range original.Params {
		if scalar(p.Type) != "Int" || p.Name == c.name {
			return fact{}, failure("input", "UNSUPPORTED", "%s: expected an unshadowed Int binder", p.Pos)
		}
		binders[i] = p.Name
	}
	f := fact{law: original}
	if clause {
		f.order = binders
	} else {
		swap := len(c.args) == 2 && c.result == "i64" && isSwap(original, c.name)
		var err error
		f.order, err = callOrder(law, c.name, binders, swap)
		if err != nil {
			return fact{}, failure("input", "UNSUPPORTED", "%s: %w", original.Name, err)
		}
		if swap {
			return fact{law: original, relation: symmetric}, nil
		}
	}
	left, err := lowerExpr(law.LHS, f.order, true)
	if err != nil {
		return fact{}, err
	}
	f.relation = left
	if !law.Predicate {
		right, err := lowerExpr(law.RHS, f.order, true)
		if err != nil {
			return fact{}, err
		}
		f.relation = "(= " + left + " " + right + ")"
	}
	if law.Requires != nil {
		guard, err := lowerExpr(law.Requires, f.order, false)
		if err != nil {
			return fact{}, err
		}
		switch r := query(c, 0, guard); r.Status {
		case smt.UNSAT:
			return fact{}, failure("input", "INVALID", "%s: requires can never hold", law.Requires.GetPos())
		case smt.SAT:
			f.relation = "(=> " + guard + " " + f.relation + ")"
		default:
			return fact{}, failure("input", "UNKNOWN", "%s: guard: %s", law.Requires.GetPos(), r.Reason)
		}
	}
	return f, nil
}

// In one pointwise law every call must use the same permutation of its
// binders. In particular, an unrelated function is not an unknown result.
func callOrder(law *ast.LawDecl, name string, binders []string, swap bool) ([]string, error) {
	var order []string
	var err error
	for _, side := range []ast.Expr{law.LHS, law.RHS} {
		ast.Walk(side, func(n ast.Node) {
			call, ok := n.(*ast.Call)
			if !ok || err != nil {
				return
			}
			fn, ok := call.Fn.(*ast.Ident)
			if !ok || fn.DisplayName() != name || types.AnnOf(fn).Ref != types.RefFunc || call.Pipe != nil || len(call.Args) != len(binders) {
				err = fmt.Errorf("%s: expected a direct call to %s", call.Pos, name)
				return
			}
			var args []string
			for _, a := range call.Args {
				id, ok := a.(*ast.Ident)
				if !ok || types.AnnOf(id).Ref != types.RefLocal || !slices.Contains(binders, id.Name) || slices.Contains(args, id.Name) {
					err = fmt.Errorf("%s: use each law parameter once", a.GetPos())
					return
				}
				args = append(args, id.Name)
			}
			if order != nil && !swap && !slices.Equal(args, order) {
				err = fmt.Errorf("%s: different target inputs in one law", call.Pos)
			}
			order = args
		})
		if err != nil {
			return nil, err
		}
	}
	if order == nil {
		return nil, fmt.Errorf("%s: no target call", law.Pos)
	}
	return order, nil
}

var binary = map[string]string{
	"+": "bvadd", "-": "bvsub", "*": "bvmul", "==": "=", "!=": "distinct",
	"<": "bvslt", "<=": "bvsle", ">": "bvsgt", ">=": "bvsge", "&&": "and", "||": "or",
}

func lowerExpr(e ast.Expr, order []string, calls bool) (string, error) {
	apply := func(op string, args ...ast.Expr) (string, error) {
		var terms []string
		for _, arg := range args {
			t, err := lowerExpr(arg, order, calls)
			if err != nil {
				return "", err
			}
			terms = append(terms, t)
		}
		return "(" + op + " " + strings.Join(terms, " ") + ")", nil
	}
	switch x := e.(type) {
	case *ast.Call:
		if calls { // All call sites already checked by lower.
			return "y", nil
		}
	case *ast.Ident:
		if i := slices.Index(order, x.Name); i >= 0 {
			return "x" + strconv.Itoa(i), nil
		}
		if calls && x.Name == "result" && types.AnnOf(x).Ref == types.RefLocal {
			return "y", nil // The synthetic local is absent from the input tuple.
		}
	case *ast.IntLit:
		return bits(x.Value), nil
	case *ast.BoolLit:
		return strconv.FormatBool(x.Value), nil
	case *ast.Binary:
		// Ord[Bool] orders false before true, not as signed bit vectors.
		if ann, ok := (*x.L.AnnSlot()).(*types.Ann); ok && ann.Type == types.Bool {
			switch x.Op {
			case "<", ">":
				a, b := x.L, x.R
				if x.Op == ">" {
					a, b = b, a
				}
				return apply("and", &ast.Unary{Op: "!", X: a}, b)
			case "<=":
				return apply("=>", x.L, x.R)
			case ">=":
				return apply("=>", x.R, x.L)
			}
		}
		if op, ok := binary[x.Op]; ok {
			return apply(op, x.L, x.R)
		}
	case *ast.Unary:
		if op, ok := map[string]string{"-": "bvneg", "!": "not"}[x.Op]; ok {
			return apply(op, x.X)
		}
	case *ast.If:
		return apply("ite", x.Cond, x.Then, x.Else)
	case *ast.BlockExpr:
		if len(x.Block.Stmts) == 0 {
			return lowerExpr(x.Block.Result, order, calls)
		}
	}
	return "", failure("input", "UNSUPPORTED", "%s: expected total scalar expression, got %T", e.GetPos(), e)
}
