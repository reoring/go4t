package symbolic

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

// Sets of Boolean results. At a join, the independent analysis unions each
// component; the relational analysis keeps separate control valuations.
type mayTruth uint8

const (
	mayNo mayTruth = 1 << iota
	mayYes
	mayEither = mayNo | mayYes
)

func mayBool(b bool) mayTruth {
	if b {
		return mayYes
	}
	return mayNo
}

func (v mayTruth) not() mayTruth           { return v>>1 | (v&mayNo)<<1 }
func (v mayTruth) and(w mayTruth) mayTruth { return (v|w)&mayNo | v&w&mayYes }
func (v mayTruth) or(w mayTruth) mayTruth  { return (v|w)&mayYes | v&w&mayNo }

// scale*source + offset in wrapping Int arithmetic. A copy keeps the very
// same term. A source split is NOT a fact about the next comparison: in
// particular current+1 == request remains unknown, even after a split.
type mayTerm struct {
	source        string
	scale, offset int64
}

func (assume mayTruth) equal(a, b mayTerm) mayTruth {
	if a.source == b.source && a.scale == b.scale {
		return mayBool(a.offset == b.offset)
	}
	current, request := mayTerm{"current", 1, 0}, mayTerm{"request", 1, 0}
	if a == current && b == request || a == request && b == current {
		return assume
	}
	return mayEither
}

// Only flat records of Bool, nullary constructors and symbolic Int.
type mayRecord map[string]any

type mayCell struct {
	s      mayRecord
	assume mayTruth
}

func (c mayCell) equality() mayTruth {
	return c.assume.equal(c.s["current"].(mayTerm), c.s["request"].(mayTerm))
}

func mayJoin(a, b any) any {
	if r, ok := a.(mayRecord); ok {
		out := maps.Clone(r)
		for k, v := range r {
			out[k] = mayJoin(v, b.(mayRecord)[k])
		}
		return out
	}
	if a == b {
		return a
	}
	if v, ok := a.(mayTruth); ok {
		return v | b.(mayTruth)
	}
	panic(fmt.Sprintf("unsupported may join: %v and %v", a, b))
}

// The only callable bodies in this evaluator are the original step and
// safe. No projection, hand-written relation or helper call is interpreted.
type mayFrame struct {
	assume mayTruth
	params []ast.Param
	args   []any
	writes uint64 // field dependencies invalidated along the selected path
}

func (f *mayFrame) call(fn *ast.FuncDecl, args ...any) any {
	if len(fn.Params) != len(args) || fn.Body == nil || len(fn.Body.Stmts) != 0 {
		panic("unsupported may function: " + fn.Name)
	}
	f.params, f.args = fn.Params, args
	return f.eval(fn.Body.Result)
}

func (f *mayFrame) eval(e ast.Expr) any {
	ann := types.AnnOf(e)
	switch x := e.(type) {
	case *ast.BlockExpr:
		if len(x.Block.Stmts) == 0 {
			return f.eval(x.Block.Result)
		}
	case *ast.Ident:
		if ann.Ref == types.RefLocal {
			for i, p := range f.params {
				if p.Name == x.Name {
					return f.args[i]
				}
			}
		}
		if ann.Ref == types.RefCtor && len(ann.Ctor.Fields) == 0 {
			return ann.Ctor.Name
		}
	case *ast.IntLit:
		return mayTerm{offset: x.Value}
	case *ast.BoolLit:
		return mayBool(x.Value)
	case *ast.Field:
		if ann.Ctor != nil && len(ann.RecordCases) == 0 {
			return f.eval(x.X).(mayRecord)[ann.Ctor.FieldNames[ann.FieldIndex]]
		}
	case *ast.RecordUpdate:
		if len(ann.RecordCases) != 0 {
			break
		}
		out := maps.Clone(f.eval(x.X).(mayRecord))
		for i, index := range ann.FieldIndexes {
			f.writes |= 1 << index
			// Simultaneous assignments: all RHSs read the old environment.
			out[ann.Ctor.FieldNames[index]] = f.eval(x.Values[i])
		}
		return out
	case *ast.If:
		switch f.eval(x.Cond).(mayTruth) {
		case mayYes:
			return f.eval(x.Then)
		case mayNo:
			return f.eval(x.Else)
		case mayEither:
			return mayJoin(f.eval(x.Then), f.eval(x.Else))
		}
	case *ast.Match:
		tag := f.eval(x.Scrut).(string)
		for _, arm := range x.Arms {
			pat, ok := arm.Pat.(*ast.PCtor)
			if !ok || len(pat.Args) != 0 || arm.Guard != nil {
				panic(fmt.Sprintf("unsupported may pattern at %s", arm.Pos))
			}
			if pat.Name == tag {
				return f.eval(arm.Body)
			}
		}
	case *ast.Unary:
		if x.Op == "!" {
			return f.eval(x.X).(mayTruth).not()
		}
	case *ast.Binary:
		a, b := f.eval(x.L), f.eval(x.R)
		switch x.Op {
		case "&&":
			return a.(mayTruth).and(b.(mayTruth))
		case "||":
			return a.(mayTruth).or(b.(mayTruth))
		case "==", "!=":
			var eq mayTruth
			switch v := a.(type) {
			case string:
				eq = mayBool(v == b.(string))
			case mayTerm:
				eq = f.assume.equal(v, b.(mayTerm))
			default:
				panic(fmt.Sprintf("unsupported may comparison at %s", x.GetPos()))
			}
			if x.Op == "!=" {
				return eq.not()
			}
			return eq
		case "+", "*":
			v, k := a.(mayTerm), b.(mayTerm)
			if k.source != "" {
				break
			}
			if x.Op == "+" {
				v.offset += k.offset
			} else {
				v.scale *= k.offset
				v.offset *= k.offset
			}
			return v
		}
	}
	panic(fmt.Sprintf("unsupported may expression %T at %s", e, e.GetPos()))
}

type mayModel struct {
	file                   string
	step, safe             *ast.FuncDecl
	fields, events, blocks []string
	cells                  []mayCell
}

func mayLoad(t *testing.T, file string) mayModel {
	t.Helper()
	f, err := parser.Parse(source(t, file))
	if err != nil {
		t.Fatal(err)
	}
	f.Name = filepath.Base(file)
	mods, err := modules.LoadStandalone(f)
	if err != nil {
		t.Fatal(err)
	}
	p, err := types.Check(mods)
	if err != nil {
		t.Fatal(err)
	}
	m := mayModel{file: file}
	for id, fn := range p.Funcs {
		if p.Owners[id] != mods[len(mods)-1].Path {
			continue
		}
		switch p.ModuleNames[id] {
		case "step":
			m.step = fn.Decl
		case "safe":
			m.safe = fn.Decl
		}
	}
	if m.step == nil || m.safe == nil {
		t.Fatal("missing detail step or safe")
	}
	for _, e := range p.DataTypes["Event"].Ctors {
		if len(e.Fields) != 0 || e.Name != p.ModuleNames[e.Name] {
			t.Fatalf("unsupported event %s", e.Name)
		}
		m.events = append(m.events, e.Name)
	}
	// Split finite controls only. Every Int field starts as a single free
	// variable, irrespective of its width or the number of reachable words.
	state := p.DataTypes["State"].Ctors[0]
	m.fields = state.FieldNames
	if len(m.fields) > 64 {
		t.Fatal("may frame exceeds 64 fields")
	}
	m.cells = []mayCell{{mayRecord{}, mayEither}}
	if file == generationFile {
		if !slices.Equal(m.events, eventNames[:]) {
			t.Fatalf("generation events %v", m.events)
		}
		m.blocks = blockNames[:]
		m.cells = []mayCell{{mayRecord{}, mayNo}, {mayRecord{}, mayYes}}
	} else if file == historyFile {
		m.blocks = []string{"Clear", "Pending", "Expired", "Bad"}
	}
	for i, name := range m.fields {
		var domain []any
		switch typ := types.Unalias(state.Fields[i]); typ {
		case types.Bool:
			domain = []any{mayNo, mayYes}
		case types.Int:
			domain = []any{mayTerm{name, 1, 0}}
		default:
			if con, ok := typ.(*types.TCon); !ok || con.Name != "Phase" {
				t.Fatalf("unsupported State.%s", name)
			}
			for _, phase := range p.DataTypes["Phase"].Ctors {
				if len(phase.Fields) != 0 {
					t.Fatalf("unsupported phase %s", phase.Name)
				}
				domain = append(domain, phase.Name)
			}
		}
		for _, c := range m.cells {
			for _, v := range domain[1:] {
				r := maps.Clone(c.s)
				r[name] = v
				m.cells = append(m.cells, mayCell{r, c.assume})
			}
			c.s[name] = domain[0]
		}
	}
	return m
}

func (m mayModel) transfer(c mayCell, event string, faulty bool) (mayCell, uint64) {
	f := mayFrame{assume: c.assume}
	var next any
	if m.file == deliveryFile {
		next = f.call(m.step, c.s, event)
	} else {
		next = f.call(m.step, c.s, event, mayBool(faulty))
	}
	return mayCell{next.(mayRecord), c.assume}, f.writes
}

func (m mayModel) safety(c mayCell) mayTruth {
	f := mayFrame{assume: c.assume}
	return f.call(m.safe, c.s).(mayTruth)
}
