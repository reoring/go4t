package scalarsynth

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/reoring/go4t/verify/smt"
)

// A single output has to work for both orders. This intersection is
// sufficient for choosing values, but not for verifying a function.
func (c contract) orbit() contract {
	if c.swap {
		c.law = "(and " + c.law + " (let ((x0 x1) (x1 x0)) " + c.law + "))"
	}
	return c
}

func (c contract) violation(value string) string {
	if c.swap {
		return violatesTerm(value, "(and "+bothOrders(c.law)+" "+symmetric+")")
	}
	return "(not " + c.holds(value) + ")"
}

func (c contract) checkDefinition(value string, checks *[]Obligation) smt.Result {
	return c.refute(checks, "definition", c.name, 0, c.violation(value))
}

// Compare the proved function with every legal value on an orbit. A second
// value can replace that orbit without changing the function anywhere else.
func (c contract) checkUniqueness(value string, checks *[]Obligation) smt.Result {
	y := fmt.Sprintf("x%d", len(c.args))
	return c.refute(checks, "uniqueness", c.name, 1, "(and "+c.orbit().holds(y)+" (distinct "+y+" "+value+"))")
}

func selectBody(c contract, chooseAny bool, depth int, checks *[]Obligation) (*expr, error) {
	orbit := c.orbit()
	g := language(c)
	budget := fitBudget{ctx: c.ctx, remaining: MaxTreeVisits}
	var rows []choiceRow
	for {
		e, err := g.fitChoices(rows, c.swap, depth, &budget)
		if err != nil {
			return nil, err
		}
		if e == nil {
			return nil, failure("selection", "BOUNDED", "%s: depth=%d, %d counterexample inputs", c.name, depth, len(rows))
		}
		e = stableSelector(e)
		value := term(e)
		bad := c.checkDefinition(value, checks)
		switch bad.Status {
		case smt.UNSAT:
			if chooseAny {
				return e, nil
			}
			// Only a total implementation licenses diagnosing ambiguity.
			switch q := c.checkUniqueness(value, checks); q.Status {
			case smt.UNSAT:
				return e, nil
			case smt.SAT:
				return nil, c.explainAmbiguity(e, g, depth, q.Model)
			default:
				return nil, failure("selection", "UNKNOWN", "uniqueness: %s", q.Reason)
			}
		case smt.SAT:
			if len(rows) == MaxRows {
				return nil, failure("selection", "BOUNDED", "%s: depth=%d, reached %d counterexample inputs", c.name, depth, MaxRows)
			}
			args := inputValues(bad.Model)
			values, err := orbit.leafValues(g, args)
			if err != nil {
				return nil, err
			}
			if len(values) == 0 {
				return nil, failure("selection", "BOUNDED", "no grammar leaf satisfies %s", c.callAt(args))
			}
			rows = append(rows, choiceRow{args, values})
			v := e.Value(args)
			if c.swap {
				reversed := []int64{args[1], args[0]}
				rows = append(rows, choiceRow{reversed, values})
				if e.Value(reversed) != v {
					continue
				}
			}
			if slices.Contains(values, v) {
				return nil, failure("selection", "UNKNOWN", "counterexample did not replay at %s", c.callAt(args))
			}
		default:
			return nil, failure("selection", "UNKNOWN", "checking %s: %s", c.name, bad.Reason)
		}
	}
}

// Reversing both the comparison and its arms only changes the branch taken
// on ties, where the two values agree. Prefer the earlier argument there so
// guarded projection equations can reduce by reflexivity.
func stableSelector(e *expr) *expr {
	if e.Op != "ite" || e.A.Op != "<" || e.B.Op != "field" || e.C.Op != "field" || e.B.N >= e.C.N {
		return e
	}
	if !(e.A.A == e.B && e.A.B == e.C || e.A.A == e.C && e.A.B == e.B) {
		return e
	}
	cmp, choice := *e.A, *e
	cmp.A, cmp.B = cmp.B, cmp.A
	choice.A, choice.B, choice.C = &cmp, e.C, e.B
	return &choice
}

func inputValues(model []any) []int64 {
	args := make([]int64, len(model))
	for i, v := range model {
		args[i] = v.(int64)
	}
	return args
}

func (c contract) callAt(args []int64) string {
	s := make([]string, len(args))
	for i, v := range args {
		s[i] = strconv.FormatInt(v, 10)
	}
	return c.name + "(" + strings.Join(s, ", ") + ")"
}

// The first output ranges over the full sort. The remaining outputs encode
// membership of each grammar leaf. A missing leaf is not a contradiction.
func (c contract) leafValues(g grammar, args []int64) ([]int64, error) {
	var q strings.Builder
	fmt.Fprintf(&q, "(and %s %s", pinned(args), c.holds(fmt.Sprintf("x%d", len(args))))
	for i, leaf := range g.leaves {
		ok := c.holds(term(leaf))
		if c.result == "i64" {
			ok = "(ite " + ok + " " + bits(1) + " " + bits(0) + ")"
		}
		fmt.Fprintf(&q, " (= x%d %s)", len(args)+1+i, ok)
	}
	q.WriteByte(')')
	r := query(c, 1+len(g.leaves), q.String())
	switch r.Status {
	case smt.UNSAT:
		return nil, failure("selection", "CONFLICT", "%s has no output", c.callAt(args))
	case smt.SAT:
		var values []int64
		for i, flag := range r.Model[len(args)+1:] {
			if flag == true || flag == int64(1) {
				v := g.leaves[i].Value(args)
				if !slices.Contains(values, v) {
					values = append(values, v)
				}
			}
		}
		return values, nil
	default:
		return nil, failure("selection", "UNKNOWN", "checking outputs of %s: %s", c.callAt(args), r.Reason)
	}
}

func projections(g grammar, depth int) []*expr {
	candidates := g.leaves[:2:2]
	if depth > 0 {
		for _, test := range g.guards {
			for i := range 2 {
				candidates = append(candidates, &expr{Op: "ite", Type: "Int", A: test, B: g.leaves[i], C: g.leaves[1-i]})
			}
		}
	}
	return candidates
}

// Only the learner constructs alternatives for a diagnostic. Rechecking a
// frozen implementation stops at a failed uniqueness gate.
func (c contract) explainAmbiguity(e *expr, g grammar, depth int, model []any) error {
	witness := func(args []int64, a, b int64) error {
		if a == b {
			return failure("selection", "UNKNOWN", "distinguishing input did not replay at %s", c.callAt(args))
		}
		if c.result == "bool" {
			return failure("selection", "UNDERSPECIFIED", "%s: candidate1=%t candidate2=%t", c.callAt(args), a != 0, b != 0)
		}
		return failure("selection", "UNDERSPECIFIED", "%s: candidate1=%d candidate2=%d", c.callAt(args), min(a, b), max(a, b))
	}
	// Prefer a small distinguishing input and a simple total alternative.
	if len(c.args) == 2 && c.result == "i64" {
		x := []int64{1, 2}
		a := e.Value(x)
		for _, other := range projections(g, depth) {
			b := other.Value(x)
			if a == b {
				continue
			}
			test := query(c, 0, c.violation(term(other)))
			if test.Status == smt.UNSAT {
				return witness(x, a, b)
			}
			if test.Status != smt.SAT {
				return failure("selection", "UNKNOWN", "checking alternative: %s", test.Reason)
			}
		}
	}
	// A legal witness need not be in the learner's grammar. Verify the
	// patched function against the original relation, including swap.
	x := inputValues(model[:len(c.args)])
	at := pinned(x)
	if c.swap {
		at = "(or " + at + " " + pinned([]int64{x[1], x[0]}) + ")"
	}
	other := &expr{Op: "const", Type: e.Type}
	switch v := model[len(x)].(type) {
	case int64:
		other.N = v
	case bool:
		if v {
			other.N = 1
		}
	}
	alt := "(ite " + at + " " + term(other) + " " + term(e) + ")"
	if replay := query(c, 0, c.violation(alt)); replay.Status != smt.UNSAT {
		return failure("selection", "UNKNOWN", "alternative at %s did not verify: %s", c.callAt(x), replay.Reason)
	}
	return witness(x, e.Value(x), other.N)
}
