package gosem

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type frame struct {
	*program
	parent  *frame // only immediately invoked literals may read a caller's locals
	vars    map[types.Object]string
	result  *types.Var
	returns []exit
}

type exit struct{ guard, value string }

func (p *program) invoke(sig *types.Signature, body *ast.BlockStmt, parent *frame, args []string) (string, error) {
	if body == nil || sig.TypeParams().Len() != 0 || sig.Variadic() || sig.Results().Len() != 1 || sig.Params().Len() != len(args) {
		return "", fmt.Errorf("unsupported function %s: need a scalar body and one result", sig)
	}
	if p.active[body] {
		return "", fmt.Errorf("unsupported recursive call")
	}
	p.active[body] = true
	defer delete(p.active, body)
	f := frame{program: p, parent: parent, vars: make(map[types.Object]string), result: sig.Results().At(0)}
	if sortOf(f.result.Type()) == "" {
		return "", fmt.Errorf("unsupported result type %s", f.result.Type())
	}
	if f.result.Name() != "" {
		f.vars[f.result] = zero(f.result.Type())
	}
	for i, arg := range args {
		param := sig.Params().At(i)
		if sortOf(param.Type()) == "" {
			return "", fmt.Errorf("unsupported parameter type %s", param.Type())
		}
		f.vars[param] = arg
	}
	stops, err := f.statement(body, "")
	if err != nil {
		return "", err
	}
	if !stops {
		return "", fmt.Errorf("not all paths return a scalar")
	}
	// Earlier returns take precedence over every subsequent statement. Since
	// all paths terminate the last return covers all remaining inputs.
	last := len(f.returns) - 1
	value := f.returns[last].value
	for i := last - 1; i >= 0; i-- {
		r := f.returns[i]
		value = p.op("ite", r.guard, r.value, value)
	}
	return value, nil
}

func zero(t types.Type) string {
	if t == types.Typ[types.Bool] {
		return "false"
	}
	return bits(0)
}

// statement returns whether every path through s returns. A guard is the
// conjunction of enclosing branch tests (empty means unconditional). Guarded
// writes let us translate the continuation just once, even after nested ifs.
func (f *frame) statement(s ast.Stmt, guard string) (bool, error) {
	switch s := s.(type) {
	case *ast.BlockStmt:
		for i, stmt := range s.List {
			stops, err := f.statement(stmt, guard)
			if err != nil {
				return false, err
			}
			if stops {
				if i+1 != len(s.List) {
					return false, fmt.Errorf("unsupported unreachable statement")
				}
				return true, nil
			}
		}
	case *ast.IfStmt:
		if s.Init != nil {
			if err := f.simple(s.Init, guard); err != nil {
				return false, err
			}
		}
		test, err := f.expr(s.Cond)
		if err != nil {
			return false, err
		}
		thenStops, err := f.statement(s.Body, f.and(guard, test))
		if err != nil || s.Else == nil {
			return false, err
		}
		elseStops, err := f.statement(s.Else, f.and(guard, "(not "+test+")"))
		return thenStops && elseStops, err
	case *ast.ReturnStmt:
		value := f.vars[f.result]
		if len(s.Results) == 1 {
			var err error
			value, err = f.expr(s.Results[0])
			if err != nil {
				return false, err
			}
		}
		f.returns = append(f.returns, exit{guard, value})
		return true, nil
	default:
		return false, f.simple(s, guard)
	}
	return false, nil
}

func (p *program) and(guard, test string) string {
	if guard == "" {
		return test
	}
	return p.op("and", guard, test)
}

func (f *frame) simple(s ast.Stmt, guard string) error {
	switch s := s.(type) {
	case *ast.DeclStmt:
		decl := s.Decl.(*ast.GenDecl)
		if decl.Tok != token.VAR {
			return fmt.Errorf("unsupported local declaration %s", decl.Tok)
		}
		for _, spec := range decl.Specs {
			v := spec.(*ast.ValueSpec)
			values, err := f.expressions(v.Values)
			if err != nil {
				return err
			}
			for i, id := range v.Names {
				var value string
				if len(values) == 0 {
					value = zero(f.info.Defs[id].Type())
				} else {
					value = values[i]
				}
				if err := f.store(id, value, guard); err != nil {
					return err
				}
			}
		}
	case *ast.AssignStmt:
		// Evaluate all RHSs in the old environment, including discards.
		values, err := f.expressions(s.Rhs)
		if err != nil {
			return err
		}
		for i, lhs := range s.Lhs {
			id, ok := ast.Unparen(lhs).(*ast.Ident)
			if !ok {
				return fmt.Errorf("unsupported assignment target %T", lhs)
			}
			value := values[i]
			if s.Tok != token.ASSIGN && s.Tok != token.DEFINE {
				value, err = f.binary(s.Tok, f.vars[f.info.Uses[id]], value)
				if err != nil {
					return err
				}
			}
			if err := f.store(id, value, guard); err != nil {
				return err
			}
		}
	case *ast.IncDecStmt:
		id, ok := ast.Unparen(s.X).(*ast.Ident)
		if !ok {
			return fmt.Errorf("unsupported increment target %T", s.X)
		}
		op := "bvadd"
		if s.Tok == token.DEC {
			op = "bvsub"
		}
		return f.store(id, f.op(op, f.vars[f.info.Uses[id]], bits(1)), guard)
	case *ast.EmptyStmt:
	default:
		return fmt.Errorf("unsupported statement %T", s)
	}
	return nil
}

func (f *frame) store(id *ast.Ident, value, guard string) error {
	if id.Name == "_" {
		return nil
	}
	obj := f.info.Defs[id]
	if obj != nil {
		if sortOf(obj.Type()) == "" {
			return fmt.Errorf("unsupported local type %s", obj.Type())
		}
	} else {
		obj = f.info.Uses[id]
		old, ok := f.vars[obj]
		if !ok {
			return fmt.Errorf("unsupported write to nonlocal %s", id)
		}
		if guard != "" {
			value = f.op("ite", guard, value, old)
		}
	}
	f.vars[obj] = value
	return nil
}
