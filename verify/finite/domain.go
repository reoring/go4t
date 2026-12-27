package finite

import (
	"fmt"
	"reflect"

	"github.com/reoring/go4t/verify"
)

// A step sets one choice in the reusable argument slots and runs all later
// choices. False stops the whole traversal. Building the chain validates even
// unvisited branches without ever computing or storing their product.
type step func() bool

type product struct {
	domain verify.Domain
	active map[reflect.Type]bool
}

func choices[T any](values []T, set func(T), next step) step {
	return func() bool {
		for _, v := range values {
			set(v)
			if !next() {
				return false
			}
		}
		return true
	}
}

func (p *product) bind(a, b reflect.Value, next step) (step, error) {
	t := b.Type()
	if err := compatible(a.Type(), t); err != nil {
		return nil, err
	}
	switch t.Kind() {
	case reflect.Bool:
		return choices([]bool{false, true}, func(v bool) {
			a.SetBool(v)
			b.SetBool(v)
		}, next), nil
	case reflect.Int64:
		if len(p.domain.Ints) == 0 {
			return nil, fmt.Errorf("missing int64 domain")
		}
		return choices(p.domain.Ints, func(v int64) {
			a.SetInt(v)
			b.SetInt(v)
		}, next), nil
	case reflect.String:
		if len(p.domain.Strings) == 0 {
			return nil, fmt.Errorf("missing string domain")
		}
		return choices(p.domain.Strings, func(v string) {
			a.SetString(v)
			b.SetString(v)
		}, next), nil
	case reflect.Struct:
		indices, err := fields(a.Type(), t)
		if err != nil {
			return nil, err
		}
		for i := len(indices) - 1; i >= 0; i-- {
			next, err = p.bind(a.Field(indices[i]), b.Field(i), next)
			if err != nil {
				return nil, fmt.Errorf("%s.%s: %w", t, t.Field(i).Name, err)
			}
		}
		return next, nil
	case reflect.Int, reflect.Interface:
		values := p.domain.Variants[t.Name()]
		if len(values) == 0 {
			return nil, fmt.Errorf("missing variants for %s", t)
		}
		if t.Kind() == reflect.Int {
			return enum(a, b, values, next)
		}
		return p.sum(a, b, values, next)
	default:
		return nil, fmt.Errorf("unsupported input type %s", t)
	}
}

func enum(a, b reflect.Value, values []any, next step) (step, error) {
	seen := make(map[int64]bool, len(values))
	for _, v := range values {
		if reflect.TypeOf(v) != b.Type() {
			return nil, fmt.Errorf("expected a %s enum value, got %T", b.Type(), v)
		}
		n := reflect.ValueOf(v).Int()
		if n < 0 || seen[n] {
			return nil, fmt.Errorf("invalid or duplicate %s ordinal %d", b.Type(), n)
		}
		seen[n] = true
	}
	return choices(values, func(v any) {
		x := reflect.ValueOf(v)
		a.SetInt(x.Int())
		b.Set(x)
	}, next), nil
}

func constructor(v any, sum reflect.Type) (reflect.Type, error) {
	t := reflect.TypeOf(v)
	if t == nil || t.Kind() != reflect.Struct || t.Name() == "" || !t.Implements(sum) || !reflect.ValueOf(v).IsZero() {
		return nil, fmt.Errorf("%T must be a zero constructor struct implementing %s", v, sum)
	}
	return t, nil
}

func (p *product) sum(a, b reflect.Value, values []any, next step) (step, error) {
	t := b.Type()
	if p.active[t] {
		return nil, fmt.Errorf("recursive input domain %s", t)
	}
	p.active[t] = true
	defer delete(p.active, t)
	originals, supplied := p.domain.Variants["original."+t.Name()]
	if !supplied {
		originals = values
	} else if len(originals) != len(values) {
		return nil, fmt.Errorf("constructor counts differ for %s and %s", a.Type(), t)
	}
	branches := make([]step, len(values))
	seen := make(map[string]bool, len(values))
	for i, v := range values {
		ctor, err := constructor(v, t)
		if err != nil {
			return nil, err
		}
		original, err := constructor(originals[i], a.Type())
		if err != nil {
			return nil, err
		}
		if original.Name() != ctor.Name() {
			return nil, fmt.Errorf("constructor names differ: %s and %s", original, ctor)
		}
		if seen[ctor.Name()] {
			return nil, fmt.Errorf("duplicate constructor %s for %s", ctor.Name(), t)
		}
		seen[ctor.Name()] = true
		left := reflect.New(original).Elem()
		right := reflect.New(ctor).Elem()
		branch, err := p.bind(left, right, func() bool {
			a.Set(left)
			b.Set(right)
			return next()
		})
		if err != nil {
			return nil, err
		}
		branches[i] = branch
	}
	return func() bool {
		for _, branch := range branches {
			if !branch() {
				return false
			}
		}
		return true
	}, nil
}
