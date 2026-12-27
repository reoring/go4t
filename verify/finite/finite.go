// Package finite compares pure, terminating Go functions on concrete inputs.
// It neither extracts a model nor assumes that a sampled run is a proof.
package finite

import (
	"fmt"
	"reflect"

	"github.com/reoring/go4t/verify"
)

// Compare runs original and generated on the product of the generated input
// domains. The last argument (and last declared field) varies fastest. A zero
// limit is unlimited. Exhaustive is relative to the supplied values: callers
// must declare every intended enum value and sum constructor in Variants.
//
// Records and tuples correspond by exact exported field names. A generated
// named int is an enum: the original int or named int must use the same
// zero-based constructor ordinals. Reflection cannot check the declarations;
// String methods are never used. For distinct sealed sums, declare the original
// zero constructor structs under Variants["original."+generatedTypeName], with
// the same names and order as the generated constructors. Without that entry
// the generated structs must implement both interfaces. Sum results correspond
// by concrete constructor name and payload fields.
func Compare(original, generated any, domain verify.Domain) verify.Report {
	c, err := prepare(original, generated)
	if err != nil {
		return unsupported(err)
	}
	// Check the limit only at a real leaf. Exhausting exactly Limit inputs
	// is different from stopping with another input left to check.
	var walk step = func() bool {
		if domain.Limit != 0 && c.report.Checked == domain.Limit {
			c.report.Verdict = verify.Bounded
			c.report.Reason = "execution limit reached"
			return false
		}
		return c.check()
	}
	p := product{domain: domain, active: make(map[reflect.Type]bool)}
	for i := len(c.right) - 1; i >= 0; i-- {
		walk, err = p.bind(c.left[i], c.right[i], walk)
		if err != nil {
			return unsupported(fmt.Errorf("argument %d: %w", i, err))
		}
	}
	if walk() {
		c.report.Verdict = verify.Exhaustive
	}
	return c.report
}

// Replay checks one solver witness. Inputs must be bool or int64, not JSON
// numbers or strings. Agreement on one witness is Tested, never Exhaustive.
func Replay(original, generated any, inputs []any) verify.Report {
	c, err := prepare(original, generated)
	if err != nil {
		return unsupported(err)
	}
	if len(inputs) != len(c.right) {
		return unsupported(fmt.Errorf("got %d inputs, want %d", len(inputs), len(c.right)))
	}
	for i, input := range inputs {
		v := reflect.ValueOf(input)
		switch input.(type) {
		case bool, int64:
		default:
			return unsupported(fmt.Errorf("argument %d: expected bool or int64, got %T", i, input))
		}
		if c.left[i].Kind() != v.Kind() || c.right[i].Kind() != v.Kind() {
			return unsupported(fmt.Errorf("argument %d: %T does not match both functions", i, input))
		}
		// Only the type name can differ here, never the width or signedness.
		c.left[i].Set(v.Convert(c.left[i].Type()))
		c.right[i].Set(v.Convert(c.right[i].Type()))
	}
	if c.check() {
		c.report.Verdict = verify.Tested
	}
	return c.report
}

type comparison struct {
	original, generated reflect.Value
	left, right         []reflect.Value
	equal               matcher
	report              verify.Report
}

func prepare(original, generated any) (*comparison, error) {
	c := &comparison{original: reflect.ValueOf(original), generated: reflect.ValueOf(generated)}
	for _, fn := range []reflect.Value{c.original, c.generated} {
		if fn.Kind() != reflect.Func || fn.IsNil() || fn.Type().IsVariadic() || fn.Type().NumOut() != 1 {
			return nil, fmt.Errorf("expected non-nil, non-variadic functions with one result")
		}
	}
	a, b := c.original.Type(), c.generated.Type()
	if a.NumIn() != b.NumIn() {
		return nil, fmt.Errorf("argument counts differ: %d and %d", a.NumIn(), b.NumIn())
	}
	equal, err := result(a.Out(0), b.Out(0))
	if err != nil {
		return nil, fmt.Errorf("result: %w", err)
	}
	c.equal = equal
	c.left = make([]reflect.Value, a.NumIn())
	c.right = make([]reflect.Value, b.NumIn())
	for i := range c.left {
		c.left[i] = reflect.New(a.In(i)).Elem()
		c.right[i] = reflect.New(b.In(i)).Elem()
	}
	return c, nil
}

func unsupported(err error) verify.Report {
	return verify.Report{Verdict: verify.Unsupported, Reason: err.Error()}
}

// A panic is not a result, even if both functions would panic. Recover only
// around the user call, not around domain construction or result comparison.
func call(fn reflect.Value, args []reflect.Value, name string) (value reflect.Value, err error) {
	defer func() {
		if cause := recover(); cause != nil {
			err = fmt.Errorf("%s function panicked (%T)", name, cause)
		}
	}()
	return fn.Call(args)[0], nil
}

func (c *comparison) check() bool {
	want, err := call(c.original, c.left, "original")
	var got reflect.Value
	if err == nil {
		got, err = call(c.generated, c.right, "generated")
	}
	if err != nil {
		c.report.Verdict = verify.Unknown
		c.report.Reason = err.Error()
	} else {
		c.report.Checked++
		equal, err := c.equal(want, got)
		if err != nil {
			c.report.Verdict = verify.Unsupported
			c.report.Reason = err.Error()
		} else if equal {
			return true
		} else {
			c.report.Verdict = verify.Counterexample
			c.report.Want, c.report.Got = want.Interface(), got.Interface()
		}
	}
	c.report.Inputs = make([]any, len(c.right))
	for i, v := range c.right {
		c.report.Inputs[i] = v.Interface()
	}
	return false
}
