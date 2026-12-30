package symbolic

import (
	"context"
	"fmt"
	"slices"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/types"
)

// Bound both inlining work and the expanded trees seen by non-memoizing
// consumers (e.g. a sequence of let x = x + x has a tiny shared DAG).
const lowerBudget = 1 << 18

type lowerer struct {
	*Model
	ctx       context.Context
	remaining int
	tags      map[string]*Expr // canonical constructor -> source enum and index
	sizes     map[*Expr]int    // saturated count of non-leaf occurrences
	deriving  map[string][]string
}

// Values are either a scalar or a flat, immutable vector in declaration order.
type lowerValue struct {
	scalar *Expr
	fields []*Expr
}

func (l *lowerer) charge(n int) error {
	if n > l.remaining {
		return cut("LOWERING_LIMIT")
	}
	l.remaining -= n
	return l.ctx.Err()
}

func (l *lowerer) lower(functions map[string]*types.FuncInfo, hints []string) error {
	l.deriving = make(map[string][]string)
	for _, f := range l.Modules[len(l.Modules)-1].Files {
		for _, decl := range f.Decls {
			if d, ok := decl.(*ast.TypeDecl); ok {
				l.deriving[d.Name] = d.Deriving
			}
		}
	}
	root := func(name string, args ...lowerValue) (lowerValue, error) {
		v, err := l.call(functions[name].Decl, nil, args)
		if err != nil {
			return lowerValue{}, fmt.Errorf("%s: %w", name, err)
		}
		for _, x := range v.fields {
			if err := l.charge(1 + l.sizes[x]); err != nil {
				return lowerValue{}, err
			}
		}
		return v, l.charge(1 + l.sizes[v.scalar])
	}
	initial, err := root("initial")
	if err != nil {
		return err
	}
	state := lowerValue{fields: make([]*Expr, len(l.Fields))}
	for i, x := range initial.fields {
		if x.Op != "const" {
			return fmt.Errorf("%w: initial field %s is not constant", ErrUnsupported, l.Fields[i].Name)
		}
		l.Initial = append(l.Initial, x.N)
		state.fields[i] = l.field(i)
	}
	if l.Target != "" {
		safe, err := root(l.Target, state)
		if err != nil {
			return err
		}
		l.Safe = safe.scalar
	}
	for _, name := range hints {
		hint, err := root(name, state)
		if err != nil {
			return err
		}
		l.Hints = append(l.Hints, hint.scalar)
	}
	for i := range l.Events {
		event := lowerValue{scalar: l.literal("Event", int64(i))}
		permit := lowerValue{scalar: l.boolean(true)}
		if l.Allowed != "" {
			permit, err = root(l.Allowed, state, event)
			if err != nil {
				return err
			}
		}
		next, err := root("step", state, event)
		if err != nil {
			return err
		}
		l.Permit = append(l.Permit, permit.scalar)
		l.Next = append(l.Next, next.fields)
	}
	return nil
}

// Fold bottom-up, evaluating at most one operator on literal children. In
// particular initial() never needs to recursively evaluate a shared DAG.
func (l *lowerer) combine(op, typ string, a, b, c *Expr) *Expr {
	if op == "ite" && b == c {
		return b
	}
	if a.Op == "const" {
		switch op {
		case "&&", "||":
			if op == "&&" && a.N == 0 || op == "||" && a.N != 0 {
				return a
			}
			return b
		}
		if b == nil || b.Op == "const" {
			literal := Expr{Op: op, Type: typ, A: a, B: b}
			return l.literal(typ, literal.Value(nil))
		}
	}
	x := l.op(op, typ, a, b, c)
	l.sizes[x] = min(lowerBudget, 1+l.sizes[a]+l.sizes[b]+l.sizes[c])
	return x
}

func (l *lowerer) choose(cond *Expr, yes, no lowerValue) (lowerValue, error) {
	if cond.Op == "const" {
		if cond.N != 0 {
			return yes, nil
		}
		return no, nil
	}
	if yes.scalar != nil {
		return lowerValue{scalar: l.combine("ite", yes.scalar.Type, cond, yes.scalar, no.scalar)}, nil
	}
	if err := l.charge(len(yes.fields)); err != nil {
		return lowerValue{}, err
	}
	out := make([]*Expr, len(yes.fields))
	for i, x := range yes.fields {
		out[i] = l.combine("ite", x.Type, cond, x, no.fields[i])
	}
	return lowerValue{fields: out}, nil
}

func (l *lowerer) record(env *lowerEnv, ctor *types.Ctor, base []*Expr, indexes []int, values []ast.Expr) (lowerValue, error) {
	if len(ctor.Data.TParams) != 0 || len(ctor.Data.Ctors) != 1 || len(ctor.FieldNames) == 0 {
		return lowerValue{}, fmt.Errorf("%w: expected a flat monomorphic record, got %s", ErrUnsupported, ctor.Data.Name)
	}
	if err := l.charge(len(ctor.Fields)); err != nil {
		return lowerValue{}, err
	}
	// An update may read an alias of its receiver in any RHS. Never mutate
	// the incoming vector, including when a let is shadowed by the update.
	var out []*Expr
	if base == nil {
		out = make([]*Expr, len(ctor.Fields))
	} else {
		out = slices.Clone(base)
	}
	for i, value := range values {
		index := i
		if indexes != nil {
			index = indexes[i]
		}
		x, err := l.scalar(env, value)
		if err != nil {
			return lowerValue{}, err
		}
		out[index] = x
	}
	return lowerValue{fields: out}, nil
}

func (l *lowerer) binary(env *lowerEnv, x *ast.Binary) (lowerValue, error) {
	a, err := l.scalar(env, x.L)
	if err != nil {
		return lowerValue{}, err
	}
	b, err := l.scalar(env, x.R)
	if err != nil {
		return lowerValue{}, err
	}
	typ := "Bool"
	switch x.Op {
	case "&&", "||":
	case "==", "!=", "<", "<=", ">", ">=":
		// Primitive instances are fixed by the isolated prelude. Only derived
		// enum instances agree by construction with constructor-index order.
		if a.Type != "Bool" && a.Type != "Int" {
			inst := types.AnnOf(x).Dicts[0].Instance
			if inst == nil || !slices.Contains(l.deriving[a.Type], inst.Class.Name) {
				return lowerValue{}, fmt.Errorf("%w: %s: custom comparison for %s", ErrUnsupported, x.Pos, a.Type)
			}
		}
	case "+", "-", "*":
		typ = "Int"
		if x.Op == "*" && a.Op != "const" && b.Op != "const" {
			return lowerValue{}, fmt.Errorf("%w: %s: multiplication requires a constant operand", ErrUnsupported, x.Pos)
		}
	default:
		return lowerValue{}, fmt.Errorf("%w: %s: operator %s", ErrUnsupported, x.Pos, x.Op)
	}
	return lowerValue{scalar: l.combine(x.Op, typ, a, b, nil)}, nil
}
