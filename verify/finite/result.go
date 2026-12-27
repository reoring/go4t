package finite

import (
	"fmt"
	"reflect"
)

// The generated side determines the mirror kind. In particular int64 is an
// Int, not an enum, even on platforms where int has the same width.
func compatible(a, b reflect.Type) error {
	if a.Kind() != b.Kind() {
		return fmt.Errorf("cannot match %s to %s", b, a)
	}
	if (b.Kind() == reflect.Int || b.Kind() == reflect.Interface) && b.PkgPath() == "" {
		return fmt.Errorf("expected a named enum or sum, got %s", b)
	}
	return nil
}

// fields maps each generated field to one direct original field. Equal counts
// and unique exported names rule out extra, hidden or promoted fields.
func fields(a, b reflect.Type) ([]int, error) {
	if a.NumField() != b.NumField() {
		return nil, fmt.Errorf("field counts differ for %s and %s", a, b)
	}
	indices := make([]int, b.NumField())
	for i := range indices {
		f := b.Field(i)
		if !f.IsExported() {
			return nil, fmt.Errorf("unexported field %s.%s", b, f.Name)
		}
		other, ok := a.FieldByName(f.Name)
		if !ok || len(other.Index) != 1 {
			return nil, fmt.Errorf("no direct field %s.%s", a, f.Name)
		}
		indices[i] = other.Index[0]
	}
	return indices, nil
}

type matcher func(a, b reflect.Value) (bool, error)

// Compile the field correspondences once, not once per execution. Only sum
// result constructors depend on the values returned by the functions.
func result(a, b reflect.Type) (matcher, error) {
	if err := compatible(a, b); err != nil {
		return nil, err
	}
	switch b.Kind() {
	case reflect.Bool:
		return func(x, y reflect.Value) (bool, error) { return x.Bool() == y.Bool(), nil }, nil
	case reflect.Int, reflect.Int64:
		return func(x, y reflect.Value) (bool, error) { return x.Int() == y.Int(), nil }, nil
	case reflect.String:
		return func(x, y reflect.Value) (bool, error) { return x.String() == y.String(), nil }, nil
	case reflect.Struct:
		indices, err := fields(a, b)
		if err != nil {
			return nil, err
		}
		tests := make([]matcher, len(indices))
		for i, j := range indices {
			tests[i], err = result(a.Field(j).Type, b.Field(i).Type)
			if err != nil {
				return nil, fmt.Errorf("%s.%s: %w", b, b.Field(i).Name, err)
			}
		}
		return func(x, y reflect.Value) (bool, error) {
			for i, test := range tests {
				if ok, err := test(x.Field(indices[i]), y.Field(i)); !ok || err != nil {
					return false, err
				}
			}
			return true, nil
		}, nil
	case reflect.Interface:
		return sumResult(), nil
	default:
		return nil, fmt.Errorf("unsupported result type %s", b)
	}
}

func sumResult() matcher {
	cache := make(map[[2]reflect.Type]matcher)
	return func(x, y reflect.Value) (bool, error) {
		x, y = x.Elem(), y.Elem()
		if x.Kind() != reflect.Struct || y.Kind() != reflect.Struct || x.Type().Name() == "" || y.Type().Name() == "" {
			return false, fmt.Errorf("expected named sum constructor structs as results")
		}
		if x.Type().Name() != y.Type().Name() {
			return false, nil
		}
		key := [2]reflect.Type{x.Type(), y.Type()}
		test := cache[key]
		if test == nil {
			var err error
			test, err = result(key[0], key[1])
			if err != nil {
				return false, err
			}
			cache[key] = test
		}
		return test(x, y)
	}
}
