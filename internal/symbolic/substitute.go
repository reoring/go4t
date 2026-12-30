package symbolic

import (
	"context"
	"fmt"

	v "github.com/reoring/go4t/verify/symbolic"
)

// Only fields actually read by x matter. An unchanged dependency returns its
// original pointer all the way up the DAG, regardless of the field index.
// Replacements themselves read the incoming state: do not descend into them.
func postExpr(m *Model, x *Expr, event int) *Expr {
	next := m.Next[event]
	memo := make(map[*Expr]*Expr)
	var sub func(*Expr) *Expr
	sub = func(x *Expr) *Expr {
		if x == nil || x.Op == "const" {
			return x
		}
		if x.Op == "field" {
			return next[x.N]
		}
		if y := memo[x]; y != nil {
			return y
		}
		a, b, c := sub(x.A), sub(x.B), sub(x.C)
		y := x
		if a != x.A || b != x.B || c != x.C {
			y = m.op(x.Op, x.Type, a, b, c)
		}
		memo[x] = y
		return y
	}
	return sub(x)
}

// Sharing is lost when a candidate is rendered as ordinary source or evaluated
// on a replay. Bound the expanded tree, not just the number of interned nodes.
func predicateFits(x *Expr) bool {
	left := 4096
	var fits func(*Expr, int) bool
	fits = func(x *Expr, depth int) bool {
		if x == nil {
			return true
		}
		left--
		return left >= 0 && depth > 0 && fits(x.A, depth-1) && fits(x.B, depth-1) && fits(x.C, depth-1)
	}
	return fits(x, 256)
}

type predicatePool struct {
	simplifier
	ctx    context.Context
	work   *v.Work
	seen   map[*Expr]bool // split keys, including active predicates
	walked map[*Expr]bool // sub-DAGs already mined for atoms and dependencies
	fields []*Expr
	list   []Predicate
	err    error
}

func (p *predicatePool) stopped() bool {
	if p.err == nil {
		p.err = p.ctx.Err()
	}
	return p.err != nil
}

func (p *predicatePool) offer(x *Expr, origin string) {
	if p.stopped() || x.Op == "const" || p.seen[predicateKey(x)] {
		return
	}
	if p.work.Candidates >= p.work.Limits.Candidates {
		p.err = cut("CANDIDATE_LIMIT")
		return
	}
	if !predicateFits(x) {
		p.err = cut("PREDICATE_SIZE_LIMIT")
		return
	}
	p.seen[predicateKey(x)] = true
	p.work.Candidates++
	p.list = append(p.list, Predicate{Expr: x, Origin: origin})
}

func predicateAtom(x *Expr) bool {
	x = predicateKey(x)
	return x.Type == "Bool" && (x.Op == "field" || x.Op == "==" || x.Op == "<")
}

func (p *predicatePool) mine(x *Expr, origin string) {
	if x == nil || p.walked[x] || p.stopped() {
		return
	}
	p.walked[x] = true
	if x.Op == "field" {
		p.fields = append(p.fields, x)
	}
	if predicateAtom(x) {
		p.offer(predicateKey(x), origin)
	}
	if x.Op == "ite" {
		p.offer(x.A, origin+" guard")
	}
	p.mine(x.A, origin)
	p.mine(x.B, origin)
	p.mine(x.C, origin)
}

func (p *predicatePool) signed(x *Expr, positive bool) *Expr {
	if positive {
		return x
	}
	return p.not(x)
}

// A guarded bad arm can be a useful split even when neither its guard nor
// its result alone separates the path. Keep an adjacent conjunct, but don't
// distribute arbitrary Boolean formulas into DNF. These local generalizations
// are proposals; the complete preimage below still includes both arms.
func (p *predicatePool) guarded(x *Expr, positive bool, sibling *Expr, origin string) {
	if p.stopped() {
		return
	}
	switch x.Op {
	case "!":
		p.guarded(x.A, !positive, sibling, origin)
	case "&&", "||":
		adjacent := func(y *Expr) *Expr {
			if (x.Op == "&&") == positive && predicateAtom(y) {
				return p.signed(y, positive)
			}
			return nil
		}
		p.guarded(x.A, positive, adjacent(x.B), origin)
		p.guarded(x.B, positive, adjacent(x.A), origin)
	case "ite":
		p.guarded(x.B, positive, nil, origin)
		p.guarded(x.C, positive, nil, origin)
		arm := func(guard, value *Expr) {
			if !predicateAtom(value) {
				return
			}
			term := p.fold("&&", "Bool", guard, p.signed(value, positive), nil)
			if sibling != nil {
				term = p.fold("&&", "Bool", sibling, term, nil)
			}
			p.offer(term, origin)
		}
		arm(x.A, x.B)
		arm(p.not(x.A), x.C)
	}
}

func (p *predicatePool) backwards(x *Expr, index int, events []int) {
	for i := len(events) - 1; i >= 0 && !p.stopped(); i-- {
		e := events[i]
		// Permit is tested in the pre-state, not substituted through its step.
		next := p.visit(postExpr(p.m, x, e))
		pre := p.fold("&&", "Bool", p.visit(p.m.Permit[e]), next, nil)
		if pre.Op == "const" && pre.N == 0 {
			return
		}
		if pre == x {
			continue
		}
		x = pre
		if !predicateFits(x) {
			p.err = cut("PREDICATE_SIZE_LIMIT")
			return
		}
		origin := fmt.Sprintf("preimage p%d via %s (suffix %d)", index, p.m.Events[e], len(events)-i)
		p.guarded(x, true, nil, origin+" guarded arm")
		p.mine(x, origin+" atom")
		p.offer(x, origin)
	}
}

func candidates(ctx context.Context, m *Model, active []Predicate, path v.Trace, w *v.Work) ([]Predicate, error) {
	p := predicatePool{
		simplifier: simplifier{m, make(map[*Expr]*Expr)}, ctx: ctx, work: w,
		seen: make(map[*Expr]bool), walked: make(map[*Expr]bool),
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, a := range active {
		p.seen[predicateKey(p.visit(a.Expr))] = true
	}
	for _, h := range m.Hints {
		p.offer(p.visit(h), "hint")
		if p.stopped() {
			return nil, p.err
		}
	}
	// Bit zero is bad. Pull every suffix back from it first, then also
	// consider the observations learned on earlier refinement rounds.
	for i, a := range active {
		p.backwards(p.visit(a.Expr), i, path.Events)
		if p.stopped() {
			return nil, p.err
		}
	}
	p.mine(p.visit(m.Safe), "source safety")
	for _, h := range m.Hints {
		p.mine(p.visit(h), "hint atom")
	}
	for _, a := range active {
		p.mine(p.visit(a.Expr), "active atom")
	}
	for e, permit := range m.Permit {
		if p.stopped() {
			return nil, p.err
		}
		x := p.visit(permit)
		if x.Op != "const" {
			origin := "source allowed " + m.Events[e]
			p.offer(x, origin)
			p.mine(x, origin)
		}
	}
	// Close only the fields read by these observations under the updates.
	// Unrelated flags and histories must not consume the candidate budget.
	for i := 0; i < len(p.fields) && !p.stopped(); i++ {
		field := p.fields[i]
		for e, row := range m.Next {
			if p.stopped() {
				return nil, p.err
			}
			raw := row[field.N]
			if raw == field {
				continue
			}
			x := p.visit(raw)
			if x != field && x.Op != "const" {
				origin := "source step " + m.Events[e]
				// A Boolean assignment may fold an if into && or ||.
				if raw.Op == "ite" && (x.Op == "&&" || x.Op == "||") {
					p.offer(p.visit(raw.A), origin+" guard")
				}
				p.mine(x, origin)
				if x.Type == "Bool" {
					p.offer(x, origin)
				}
			}
		}
	}
	for _, field := range p.fields {
		for label := range m.Enums[field.Type] {
			if p.stopped() {
				return nil, p.err
			}
			x := p.fold("==", "Bool", field, m.literal(field.Type, int64(label)), nil)
			p.offer(x, "enum distinction")
		}
	}
	if p.stopped() {
		return nil, p.err
	}
	return p.list, nil
}
