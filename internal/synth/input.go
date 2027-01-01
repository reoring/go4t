package synth

import (
	"fmt"
	"slices"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

// Input is a typed request, not a solved Table. The source stays untouched;
// the checked view contains a bodyless target and typed propositions.
type Input struct {
	*types.Requirements
	Target     *ast.FuncDecl
	ChooseAny  bool
	Conditions []Condition
	Proofs     []*ast.ProofDecl // Authored syntax, before module qualification.
}

// Condition associates a checked proposition with its role and source. A
// clause binds result locally; it never grants an implementation permission
// to assume a corresponding equation about a call.
type Condition struct {
	Law         *ast.LawDecl // Typed proposition with resolved references.
	Original    *ast.LawDecl // Unqualified proposition (including expanded clauses).
	Clause      *parser.SpecClause
	Independent bool
}

// CheckInput analyzes one standalone document. It never enumerates inputs,
// selects a body, checks a proof or asks whether a guard is satisfiable.
func CheckInput(file *ast.File) (*Input, error) {
	in := &Input{}
	view := *file
	view.Decls = slices.Clone(file.Decls)
	group, err := expandRules(&view)
	if err != nil {
		return nil, err
	}
	var spec *parser.SpecDecl
	laws := make(map[string]*ast.LawDecl)
	independent := make(map[string]bool)
	for i, decl := range view.Decls {
		switch d := decl.(type) {
		case *parser.SpecDecl:
			if spec != nil {
				return nil, analysisError(d, "duplicate spec; expected one target")
			}
			spec = d
			continue
		case *parser.AnyDecl:
			in.ChooseAny = true
			view.Decls[i] = d.FuncDecl
		case *parser.InvariantDecl:
			independent[d.Name] = true
			view.Decls[i] = d.LawDecl
		case *ast.ProofDecl:
			in.Proofs = append(in.Proofs, d)
		case *ast.TypeDecl, *ast.LawDecl, *ast.FuncDecl:
		default:
			return nil, analysisError(d, "unsupported synthesis declaration")
		}
		switch d := view.Decls[i].(type) {
		case *ast.FuncDecl:
			if d.Extern != nil {
				return nil, analysisError(d, "synthesis does not allow extern functions")
			}
			if d.Body == nil {
				if in.Target != nil {
					return nil, analysisError(d, "expected only one synth func")
				}
				in.Target = d
			}
		case *ast.LawDecl:
			if laws[d.Name] != nil {
				return nil, analysisError(d, "duplicate law %s", d.Name)
			}
			laws[d.Name] = d
		}
	}
	if spec != nil {
		if in.Target == nil {
			in.Target = &spec.FuncDecl
		} else if err := matchSignature(in.Target, spec); err != nil {
			return nil, err
		}
	}
	if in.Target == nil {
		return nil, &types.Error{File: file.Name, Pos: file.PackagePos, End: file.PackageEnd, Msg: "expected one synth func or spec"}
	}
	// Expansion turns a rules group into ordinary laws. Do not let that
	// erase the finite-record restriction on the scalar or editor path.
	if group != nil {
		param, ok := group.source.Params[0].Type.(*ast.TypeName)
		if !ok || group.source.Name != in.Target.Name || !slices.ContainsFunc(view.Decls, func(decl ast.Decl) bool {
			d, ok := decl.(*ast.TypeDecl)
			return ok && d.Name == param.Name && len(d.TParams) == 0 && len(d.Ctors) == 1 && len(d.Ctors[0].FieldNames) > 0
		}) {
			return nil, analysisError(group.source, "UNSUPPORTED: rules require a single finite record target")
		}
	}
	if spec == nil && len(laws) == len(independent) {
		return nil, analysisError(in.Target, "synthesis requires a defining law or spec; invariants cannot define %s", in.Target.Name)
	}
	for _, proof := range in.Proofs {
		if err := resolveProof(proof, laws[proof.Name]); err != nil {
			return nil, err
		}
		var err error
		ast.Walk(proof.Body, func(n ast.Node) {
			rw, ok := n.(*ast.TRewrite)
			if !ok || err != nil {
				return
			}
			// Resolve against authored names before introducing clause names.
			if laws[rw.Law.Name] == nil {
				err = analysisError(rw.Law, "unknown law %s", rw.Law.Name)
			} else if independent[rw.Law.Name] {
				err = analysisError(rw.Law, "proof %s cannot rewrite invariant %s", proof.Name, rw.Law.Name)
			}
		})
		if err != nil {
			return nil, err
		}
	}
	if spec != nil || in.ChooseAny {
		if err := scalarTarget(in.Target); err != nil {
			return nil, err
		}
	}
	var clauses map[ast.Pos]*parser.SpecClause
	if spec != nil {
		var err error
		clauses, err = lowerSpec(&view, spec, in.Target, laws)
		if err != nil {
			return nil, err
		}
	}
	mods, err := modules.LoadStandalone(&view)
	if err != nil {
		return nil, err
	}
	in.Requirements, err = types.CheckRequirements(mods)
	if err != nil {
		return nil, err
	}
	// The checker qualifies names on a private copy. Identify roles by the
	// original declaration positions rather than qualified spellings.
	for i, original := range view.Decls {
		if law, ok := original.(*ast.LawDecl); ok {
			typed := in.Entry().Decls[i].(*ast.LawDecl)
			in.Conditions = append(in.Conditions, Condition{Law: typed, Original: law, Clause: clauses[law.Pos], Independent: independent[law.Name]})
		}
	}
	return in, nil
}

func matchSignature(target *ast.FuncDecl, spec *parser.SpecDecl) error {
	if target.Name != spec.Name || len(target.Params) != len(spec.Params) {
		return analysisError(spec, "spec must match synth func %s with %d arguments", target.Name, len(target.Params))
	}
	for i, p := range spec.Params {
		if !sameType(target.Params[i].Type, p.Type) {
			return analysisError(p.Type, "spec argument %d does not match synth func %s", i+1, target.Name)
		}
	}
	if !sameType(target.Ret, spec.Ret) {
		return analysisError(spec.Ret, "spec result type does not match synth func %s", target.Name)
	}
	return nil
}

func scalarTarget(fn *ast.FuncDecl) error {
	if len(fn.TParams) != 0 || len(fn.Params) < 1 || len(fn.Params) > 3 {
		return analysisError(fn, "expected one to three monomorphic Int arguments")
	}
	for _, p := range fn.Params {
		if t, ok := p.Type.(*ast.TypeName); !ok || t.Name != "Int" || len(t.Args) != 0 {
			return analysisError(p.Type, "expected an Int argument")
		}
	}
	if t, ok := fn.Ret.(*ast.TypeName); !ok || (t.Name != "Int" && t.Name != "Bool") || len(t.Args) != 0 {
		return analysisError(fn.Ret, "expected an Int or Bool result")
	}
	return nil
}

func lowerSpec(view *ast.File, spec *parser.SpecDecl, target *ast.FuncDecl, laws map[string]*ast.LawDecl) (map[ast.Pos]*parser.SpecClause, error) {
	if spec.Name == "result" {
		return nil, analysisError(spec, "result is reserved inside a spec")
	}
	params := make([]ast.Param, len(spec.Params)+1)
	copy(params, spec.Params)
	for i := range spec.Params {
		if spec.Params[i].Name == "result" {
			return nil, analysisError(&spec.Params[i], "result is reserved inside a spec")
		}
	}
	params[len(spec.Params)] = ast.Param{Name: "result", Type: spec.Ret}
	clauses := make(map[ast.Pos]*parser.SpecClause, len(spec.Clauses))
	decls := make([]ast.Decl, 0, len(view.Decls)+len(spec.Clauses))
	for _, d := range view.Decls {
		if d != spec {
			decls = append(decls, d)
			continue
		}
		if target == &spec.FuncDecl {
			decls = append(decls, target)
		}
		for i := range spec.Clauses {
			cl := &spec.Clauses[i]
			if err := checkClause(spec.Params, cl); err != nil {
				return nil, err
			}
			name := fmt.Sprintf("_specClause%d", i+1)
			// An input occurrence must never become a synthetic law's
			// declaration when the editor resolves source tokens.
			for laws[name] != nil || name == target.Name || slices.ContainsFunc(spec.Params, func(p ast.Param) bool { return p.Name == name }) {
				name += "_"
			}
			law := &ast.LawDecl{Pos: cl.Pos, End: cl.End, Name: name, Params: params,
				Requires: cl.Guard, Predicate: true, LHS: cl.Predicate,
				RHS: &ast.BoolLit{Value: true, ExprBase: ast.ExprBase{Pos: cl.Predicate.GetPos(), End: cl.End}}}
			clauses[cl.Pos] = cl
			decls = append(decls, law)
		}
	}
	view.Decls = decls
	return clauses, nil
}

func checkClause(params []ast.Param, clause *parser.SpecClause) error {
	var err error
	usesResult := false
	for _, part := range []ast.Expr{clause.Guard, clause.Predicate} {
		ast.Walk(part, func(n ast.Node) {
			if err != nil {
				return
			}
			switch x := n.(type) {
			case *ast.Ident:
				if x.Name == "result" {
					if part == clause.Guard {
						err = analysisError(x, "result is not allowed in a spec guard")
					}
					usesResult = true
				} else if !slices.ContainsFunc(params, func(p ast.Param) bool { return p.Name == x.Name }) {
					err = analysisError(x, "unknown spec input %s", x.Name)
				}
			case *ast.Call:
				err = analysisError(x, "use result instead of a call in a spec")
			case *ast.IntLit, *ast.BoolLit, *ast.Unary, *ast.If, *ast.BlockExpr:
			case *ast.Block:
				if len(x.Stmts) != 0 {
					err = analysisError(x, "spec branches must be single expressions")
				}
			case *ast.Binary:
				switch x.Op {
				case "+", "-", "*", "==", "!=", "<", "<=", ">", ">=", "&&", "||":
				default:
					err = analysisError(x, "unsupported spec operator %s", x.Op)
				}
			default:
				err = analysisError(n, "expected a scalar spec expression")
			}
		})
		if err != nil {
			return err
		}
	}
	if !usesResult {
		return analysisError(clause.Predicate, "spec predicate must refer to result")
	}
	return nil
}
