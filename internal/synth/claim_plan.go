package synth

import (
	"math/bits"
	"strconv"

	"github.com/reoring/go4t/ast"
)

// A cube uses the original record strides. A zero in fixed denotes a free
// field, not an assumption that the field is false. positive is a subset.
type cube struct {
	fixed, positive int
}

func (c cube) count(rows int) int { return rows >> bits.OnesCount(uint(c.fixed)) }

// overlay applies a record update simultaneously, including writes of false.
func (c cube) overlay(update cube) cube {
	return cube{c.fixed | update.fixed, c.positive&^update.fixed | update.positive}
}

// claimPlan is resolved before solving. Simple claims keep their original
// statement; relational claims describe a predicate or a tuple of calls on
// the same binder. Updates never constrain the binder itself.
type claimPlan struct {
	guard     cube
	predicate *ast.FuncDecl
	updates   []cube
	expected  []string
}

// residual interprets a validated flat or cut tree until a free input is
// needed. Every completion of the cube reaches the same leaf if bit is zero.
func (d *decisionReader) residual(expr ast.Expr, c cube) (value string, bit int) {
	for {
		switch x := expr.(type) {
		case *ast.Match:
			var test bool
			if f, ok := x.Scrut.(*ast.Field); ok {
				bit := d.stride[f.Name]
				if c.fixed&bit == 0 {
					return "", bit
				}
				test = c.positive&bit != 0
			} else {
				v, bit := d.residual(x.Scrut, c)
				if bit != 0 {
					return "", bit
				}
				test = v == "true"
			}
			i := 0
			if test {
				i = 1
			}
			expr = x.Arms[i].Body
		case *ast.BoolLit:
			return strconv.FormatBool(x.Value), 0
		case *ast.Ident:
			return x.Name, 0
		}
	}
}
