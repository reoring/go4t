package nativebind

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/types"
	"slices"
	"strings"

	"github.com/reoring/go4t/internal/native"
)

func (b *binder) yields(stage *native.Stage) error {
	p := b.plan
	if len(p.Yields) == 0 && stage.Result == "Bool" && types.Identical(p.Ref.Output, types.Typ[types.Bool]) {
		return nil
	}
	if len(p.Yields) > len(stage.Outcomes) {
		var extra string
		for outcome := range p.Yields {
			if !slices.Contains(stage.Outcomes, outcome) && (extra == "" || outcome < extra) {
				extra = outcome
			}
		}
		return fmt.Errorf("unknown yield %q for %s", extra, stage.Result)
	}
	target, err := parser.ParseExpr(p.OutputType)
	if err != nil {
		return err
	}
	seen := make(map[string]string)
	for _, outcome := range stage.Outcomes {
		y, ok := p.Yields[outcome]
		if !ok || y.Text == "" || y.From {
			return fmt.Errorf("missing yield expression for %s", outcome)
		}
		key, fixed, err := b.yield(&y, target)
		if err != nil {
			return fmt.Errorf("yield %s at %s: %w", outcome, y.Pos, err)
		}
		if fixed {
			if other, duplicate := seen[key]; duplicate {
				return fmt.Errorf("yields %s and %s have the same constant result", other, outcome)
			}
			seen[key] = outcome
		}
		p.Yields[outcome] = y
	}
	return nil
}

func (b *binder) yield(y *native.Expr, target ast.Expr) (string, bool, error) {
	e, err := b.typed(y.Text, target)
	if err != nil {
		return "", false, err
	}
	var key string
	var fixed bool
	if st, ok := b.plan.Ref.Output.Underlying().(*types.Struct); ok {
		lit, ok := e.(*ast.CompositeLit)
		if !ok || !types.Identical(b.info.TypeOf(lit), b.plan.Ref.Output) {
			return "", false, fmt.Errorf("expected keyed literal of %s", b.plan.OutputType)
		}
		lit.Type = target
		key, fixed, err = b.recordYield(st, lit)
	} else {
		var v constant.Value
		v, err = b.yieldValue(e)
		if v != nil {
			key, fixed = v.ExactString(), true
		}
	}
	if err != nil {
		return "", false, err
	}
	y.Text, err = canonical(e)
	return key, fixed, err
}

func (b *binder) yieldValue(e ast.Expr) (constant.Value, error) {
	v := b.info.Types[e].Value
	if v == nil && b.path(e) == "" {
		return nil, fmt.Errorf("expected an assignable constant or direct input copy, got %s", types.ExprString(e))
	}
	return v, b.expression(e)
}

func (b *binder) recordYield(st *types.Struct, lit *ast.CompositeLit) (string, bool, error) {
	// go/types already checked key identity, uniqueness and assignability.
	// It intentionally allows omitted fields; native yields must spell them out.
	values := make(map[string]constant.Value, len(lit.Elts))
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			return "", false, fmt.Errorf("expected keyed fields of %s", b.plan.OutputType)
		}
		id, ok := kv.Key.(*ast.Ident)
		if !ok {
			return "", false, fmt.Errorf("expected a field name in %s", b.plan.OutputType)
		}
		kv.Value = ast.Unparen(kv.Value)
		v, err := b.yieldValue(kv.Value)
		if err != nil {
			return "", false, fmt.Errorf("field %s: %w", id.Name, err)
		}
		values[id.Name] = v
	}
	// Compare constant tuples in declaration order, independent of spelling
	// or key order. ExactString quotes strings, so NUL is a safe separator.
	var key strings.Builder
	fixed := true
	for i := range st.NumFields() {
		name := st.Field(i).Name()
		v, present := values[name]
		if !present {
			return "", false, fmt.Errorf("missing explicit value for field %s", name)
		}
		if v == nil {
			fixed = false
		} else if fixed {
			key.WriteString(v.ExactString())
			key.WriteByte(0)
		}
	}
	return key.String(), fixed, nil
}
