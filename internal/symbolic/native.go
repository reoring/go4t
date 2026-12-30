package symbolic

import (
	"context"

	v "github.com/reoring/go4t/verify/symbolic"
)

// Substitute only the observed predicates. In particular, neither frame size
// nor the number of unrelated Boolean fields determines the split space.
func nativePost(m *Model, active []Predicate, relational bool, _ *v.Work) v.Post {
	before := make([]*Expr, len(active))
	var invert uint64
	for i, p := range active {
		x := simplify(m, p.Expr)
		if x.Op == "!" {
			x = x.A
			invert |= 1 << i
		}
		before[i] = x
	}
	type transfer struct {
		permit *Expr
		after  []*Expr
	}
	events := make([]transfer, len(m.Next))
	truth := [2]*Expr{m.boolean(false), m.boolean(true)}
	return func(ctx context.Context, from uint64, event int) ([]v.Cube, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		t := &events[event]
		if t.permit == nil {
			t.permit = simplify(m, m.Permit[event])
		}
		if t.permit == truth[0] {
			return nil, nil
		}
		if t.after == nil {
			t.after = make([]*Expr, len(active))
			for i, p := range active {
				t.after[i] = simplify(m, postExpr(m, p.Expr, event))
			}
		}
		r := nativeRow{m: m, truth: truth, before: before, from: from ^ invert, permit: t.permit, after: t.after,
			memo: make(map[*Expr]nativeValue)}
		if relational {
			// A precision cap, not a state/edge cutoff: beyond it we emit
			// the whole undecided cube, never a prefix of its alternatives.
			r.splits = 4096
			r.path = make(map[*Expr]*Expr)
		}
		if err := r.visit(ctx); err != nil {
			return nil, err
		}
		return r.out, nil
	}
}

type nativeValue struct {
	x    *Expr // a literal or symbolic Int; nil until need is decided
	need *Expr // a finite field or a canonical comparison of symbolic Ints
}

type nativeRow struct {
	m      *Model
	truth  [2]*Expr
	before []*Expr
	from   uint64
	permit *Expr
	after  []*Expr
	splits int
	path   map[*Expr]*Expr
	memo   map[*Expr]nativeValue
	seen   map[v.Cube]bool
	out    []v.Cube
}

func (r *nativeRow) visit(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	clear(r.memo)
	// Seed exact frames and known subexpressions. Check each assumption
	// *below* its own memo entry so compound predicates constrain the path.
	for i, x := range r.before {
		want := r.truth[r.from>>i&1]
		if old := r.memo[x].x; old != nil && old != want {
			return nil
		}
		r.memo[x] = nativeValue{x: want}
	}
	var d *Expr
	for _, x := range r.before {
		got := r.compute(x)
		if got.x != nil && got.x != r.memo[x].x {
			return nil
		}
		if d == nil {
			d = got.need
		}
	}
	permit := r.eval(r.permit)
	if permit.x == r.truth[0] {
		return nil
	}
	if d == nil {
		d = permit.need
	}
	var c v.Cube
	for i, x := range r.after {
		got := r.eval(x)
		if got.x != nil {
			c.Known |= 1 << i
			c.Value |= uint64(got.x.N) << i
		} else if d == nil {
			d = got.need
		}
	}
	if d != nil && r.splits > 0 {
		n := 2
		if d.Type != "Bool" {
			n = len(r.m.Enums[d.Type])
		}
		if n <= r.splits {
			r.splits -= n
			for i := range n {
				if d.Type == "Bool" {
					r.path[d] = r.truth[i]
				} else {
					r.path[d] = r.m.literal(d.Type, int64(i))
				}
				if err := r.visit(ctx); err != nil {
					return err
				}
			}
			delete(r.path, d)
			return nil
		}
	}
	if len(r.out) == 0 {
		r.out = append(r.out, c)
	} else if c != r.out[0] && !r.seen[c] {
		if r.seen == nil {
			r.seen = make(map[v.Cube]bool)
		}
		r.seen[c] = true
		r.out = append(r.out, c)
	}
	return nil
}

func (r *nativeRow) eval(x *Expr) nativeValue {
	if y, ok := r.memo[x]; ok {
		return y
	}
	y := r.compute(x)
	r.memo[x] = y
	return y
}

func (r *nativeRow) compute(x *Expr) nativeValue {
	if x.Op == "const" || x.Op == "field" {
		return r.scalar(x)
	}
	a := r.eval(x.A)
	if x.Op == "&&" || x.Op == "||" {
		decisive := r.truth[0]
		if x.Op == "||" {
			decisive = r.truth[1]
		}
		if a.x == decisive {
			return a
		}
		b := r.eval(x.B)
		if a.x != nil || b.x == decisive {
			return b
		}
		return a
	}
	if a.x == nil {
		return a
	}
	switch x.Op {
	case "!":
		return nativeValue{x: r.truth[1-a.x.N]}
	case "ite":
		if a.x.N != 0 {
			return r.eval(x.B)
		}
		return r.eval(x.C)
	}
	b := r.eval(x.B)
	if b.x == nil {
		return b
	}
	if a.x.Op == "const" && b.x.Op == "const" {
		ground := Expr{Op: x.Op, A: a.x, B: b.x}
		if x.Type == "Bool" {
			return nativeValue{x: r.truth[ground.Value(nil)]}
		}
		return nativeValue{x: r.m.literal(x.Type, ground.Value(nil))}
	}
	if x.A != a.x || x.B != b.x {
		// Selecting a branch can expose an identity, or the same comparison
		// as a guard or preimage. Reuse the DAG's canonical operand order.
		x = simplify(r.m, r.m.op(x.Op, x.Type, a.x, b.x, nil))
	}
	return r.scalar(x)
}

// An unresolved integer comparison is one Boolean decision. Its complement
// and its occurrences in all other expressions share that same decision.
func (r *nativeRow) scalar(x *Expr) nativeValue {
	if x.Op == "const" || x.Type == "Int" {
		return nativeValue{x: x}
	}
	if known, ok := r.memo[x]; ok {
		return known
	}
	if y := r.path[x]; y != nil {
		return nativeValue{x: y}
	}
	return nativeValue{need: x}
}
