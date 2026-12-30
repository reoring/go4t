package symbolic

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

const refReservationFile = "reservation/model.gt"

// C uses only initial, step and safe. Fields are in checked constructor order;
// scalar values are either bool or wrapping int64. No may/project or proof AST
// participates in discovering predicates (in particular, no match in a proof).
type refState [5]any

type refPredicate struct {
	x            ast.Expr
	name, origin string
}

type refModel struct {
	file      string
	faulty    bool
	names     map[string]string
	events    []string
	initial   refState
	step, bad ast.Expr
	source    []refPredicate
	basis     []refState
}

func refLoad(t *testing.T, file string, faulty bool) *refModel {
	t.Helper()
	f, err := parser.Parse(source(t, file))
	if err != nil {
		t.Fatal(err)
	}
	mods, err := modules.LoadStandalone(f)
	if err != nil {
		t.Fatal(err)
	}
	p, err := types.Check(mods)
	if err != nil {
		t.Fatal(err)
	}
	m := &refModel{file: file, faulty: faulty, names: p.ModuleNames}
	for _, c := range p.DataTypes["Event"].Ctors {
		m.events = append(m.events, p.ModuleNames[c.Name])
	}
	if file == generationFile && !slices.Equal(m.events, eventNames[:]) {
		t.Fatalf("generation events %v", m.events)
	}
	body := map[string]ast.Expr{}
	for id, fn := range p.Funcs {
		if p.Owners[id] == mods[len(mods)-1].Path && fn.Decl.Body != nil {
			body[p.ModuleNames[id]] = fn.Decl.Body.Result
		}
	}
	m.step = body["step"]
	m.bad = &ast.Unary{Op: "!", X: body["safe"]}
	m.initial = m.eval(body["initial"], refState{}, "").(refState)
	for _, name := range []string{"step", "safe"} {
		m.source = append(m.source, refAtoms(body[name], "source "+name)...)
	}
	if file == deliveryFile {
		for i := range 16 {
			m.basis = append(m.basis, refState{i&1 != 0, i&2 != 0, i&4 != 0, i&8 != 0})
		}
	} else {
		// For these two fixtures the only numeric tests in this experiment
		// are request-current in {0,1}. One more Advance pulls 1 back to 2.
		// Copy/reserve reset the difference, so all other differences have
		// the same one-step observations. Include a separate wrap control.
		for _, pair := range [][2]int64{{0, 0}, {0, 1}, {0, 2}, {0, -1}, {math.MaxInt64, math.MinInt64}} {
			for i := range 8 {
				m.basis = append(m.basis, refState{pair[0], pair[1], i&1 != 0, i&2 != 0, i&4 != 0})
			}
		}
	}
	return m
}

func (m *refModel) arm(x *ast.Match, event string) ast.Expr {
	for _, arm := range x.Arms {
		if arm.Guard == nil && m.names[arm.Pat.(*ast.PCtor).Name] == event {
			return arm.Body
		}
	}
	panic("unhandled event " + event)
}

// Concrete interpreter of the fixture subset, also used to evaluate predicates.
func (m *refModel) eval(x ast.Expr, s refState, event string) any {
	value := func(y ast.Expr) any { return m.eval(y, s, event) }
	switch n := x.(type) {
	case *ast.BlockExpr:
		if len(n.Block.Stmts) == 0 {
			return value(n.Block.Result)
		}
	case *ast.Ident:
		switch n.Name {
		case "s":
			return s
		case "g":
			return int64(0)
		case "faulty":
			return m.faulty
		}
	case *ast.IntLit:
		return n.Value
	case *ast.BoolLit:
		return n.Value
	case *ast.Field:
		return s[types.AnnOf(n).FieldIndex]
	case *ast.Call: // initial's positional State constructor
		var out refState
		for i, arg := range n.Args {
			out[i] = value(arg)
		}
		return out
	case *ast.RecordUpdate:
		out := s
		for i, field := range types.AnnOf(n).FieldIndexes {
			out[field] = value(n.Values[i])
		}
		return out
	case *ast.Match:
		return value(m.arm(n, event))
	case *ast.If:
		if value(n.Cond).(bool) {
			return value(n.Then)
		}
		return value(n.Else)
	case *ast.Unary:
		if n.Op == "!" {
			return !value(n.X).(bool)
		}
	case *ast.Binary:
		switch n.Op {
		case "+":
			return value(n.L).(int64) + value(n.R).(int64)
		case "==":
			return value(n.L) == value(n.R)
		case "&&":
			return value(n.L).(bool) && value(n.R).(bool)
		case "||":
			return value(n.L).(bool) || value(n.R).(bool)
		}
	}
	panic(fmt.Sprintf("outside C's fixture subset: %T at %v", x, x.GetPos()))
}

func (m *refModel) next(s refState, event string) refState {
	return m.eval(m.step, s, event).(refState)
}
func (m *refModel) holds(x ast.Expr, s refState) bool { return m.eval(x, s, "").(bool) }

// Simultaneous substitution. Never rewrite a replacement through the same
// update, and never mutate a shared source node.
func refSub(x ast.Expr, u *ast.RecordUpdate) ast.Expr {
	sub := func(y ast.Expr) ast.Expr { return refSub(y, u) }
	switch n := x.(type) {
	case *ast.Field:
		if i := slices.Index(types.AnnOf(u).FieldIndexes, types.AnnOf(n).FieldIndex); i >= 0 {
			return u.Values[i]
		}
	case *ast.Binary:
		return &ast.Binary{Op: n.Op, L: sub(n.L), R: sub(n.R)}
	case *ast.Unary:
		return &ast.Unary{Op: n.Op, X: sub(n.X)}
	case *ast.If:
		return &ast.If{Cond: sub(n.Cond), Then: sub(n.Then), Else: sub(n.Else)}
	case *ast.BoolLit, *ast.IntLit, *ast.Ident:
	default:
		panic(fmt.Sprintf("unsupported postcondition %T", x))
	}
	return x
}

// Distribute a postcondition over *both* branches of the actual step. In
// particular, the preimage of an update alone need not hold on a no-op arm.
func (m *refModel) pull(x ast.Expr, event string, post ast.Expr) ast.Expr {
	recur := func(y ast.Expr) ast.Expr { return m.pull(y, event, post) }
	switch n := x.(type) {
	case *ast.BlockExpr:
		if len(n.Block.Stmts) == 0 {
			return recur(n.Block.Result)
		}
	case *ast.Match:
		return recur(m.arm(n, event))
	case *ast.If:
		return &ast.If{Cond: n.Cond, Then: recur(n.Then), Else: recur(n.Else)}
	case *ast.RecordUpdate:
		return refSub(post, n)
	case *ast.Ident:
		if n.Name == "s" {
			return post
		}
	}
	panic(fmt.Sprintf("unsupported step %T", x))
}

// Only Bool fields and equalities of fields / sums are primitive tests.
func refAtomText(x ast.Expr) string {
	switch n := x.(type) {
	case *ast.Field:
		return "s." + n.Name
	case *ast.IntLit:
		return fmt.Sprint(n.Value)
	case *ast.Binary:
		return refAtomText(n.L) + " " + n.Op + " " + refAtomText(n.R)
	}
	panic(fmt.Sprintf("unsupported atom %T", x))
}

func refAtoms(x ast.Expr, origin string) []refPredicate {
	var out []refPredicate
	ast.Walk(x, func(node ast.Node) {
		switch n := node.(type) {
		case *ast.Field:
			if types.AnnOf(n).Type != types.Bool {
				return
			}
		case *ast.Binary:
			if n.Op != "==" {
				return
			}
		default:
			return
		}
		e := node.(ast.Expr)
		out = append(out, refPredicate{e, refAtomText(e), origin})
	})
	return out
}

func (m *refModel) preimages(t *testing.T, post ast.Expr, word ...string) []refPredicate {
	x := post
	for i := len(word) - 1; i >= 0; i-- {
		x = m.pull(m.step, word[i], x)
	}
	for _, s := range m.basis {
		end := s
		for _, e := range word {
			end = m.next(end, e)
		}
		if m.holds(x, s) != m.holds(post, end) {
			t.Fatalf("preimage %v disagrees with replay from %v", word, s)
		}
	}
	origin := fmt.Sprintf("pre%v", word)
	return append(refAtoms(x, origin), refPredicate{x, origin, origin})
}

// Check the interpreter independently against ground terms of the unchanged
// functions, not just the rows reached during a successful search.
func TestRefinementDetailOracle(t *testing.T) {
	for _, tc := range []struct {
		file   string
		faulty bool
	}{
		{generationFile, false}, {generationFile, true}, {deliveryFile, false}, {refReservationFile, false},
	} {
		m := refLoad(t, tc.file, tc.faulty)
		state := func(s refState) string {
			if tc.file == deliveryFile {
				return fmt.Sprintf("State(%t,%t,%t,%t)", s[0], s[1], s[2], s[3])
			}
			return fmt.Sprintf("State(%d,%d,%t,%t,%t)", s[0], s[1], s[2], s[3], s[4])
		}
		arg, fault := "", ""
		if tc.file == generationFile {
			arg, fault = "0", fmt.Sprintf(",%t", tc.faulty)
		}
		var b strings.Builder
		b.WriteString(source(t, tc.file))
		fmt.Fprintf(&b, "\nlaw refStart() { initial(%s) == %s }\n", arg, state(m.initial))
		for i, s := range m.basis {
			fmt.Fprintf(&b, "law refSafe%d() { safe(%s) == %t }\n", i, state(s), !m.holds(m.bad, s))
			for _, e := range m.events {
				fmt.Fprintf(&b, "law ref%s%d() { step(%s,%s%s) == %s }\n", e, i, state(s), e, fault, state(m.next(s, e)))
			}
		}
		if out, code := checkGT(t, b.String()); code != 0 {
			t.Fatalf("C oracle %s: %s", tc.file, out)
		}
		t.Logf("C ground oracle %s faulty=%t states=%d steps=%d", tc.file, tc.faulty, len(m.basis), len(m.basis)*len(m.events))
	}
}
