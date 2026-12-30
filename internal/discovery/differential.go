package discovery

import (
	"cmp"
	"context"
	"slices"
	"strconv"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/symbolic"
	v "github.com/reoring/go4t/verify/discovery"
)

func schema(m *symbolic.Model) v.Schema {
	s := v.Schema{
		Fields: make([]v.Field, len(m.Fields)), Enums: make(map[string][]string, len(m.Enums)),
		Events: slices.Clone(m.Events), Allowed: m.Allowed,
	}
	for i, f := range m.Fields {
		s.Fields[i] = v.Field(f)
	}
	for typ, labels := range m.Enums {
		s.Enums[typ] = slices.Clone(labels)
	}
	if m.Allowed != "" {
		s.Permit = differentialPermit(m)
	}
	return s
}

// Hash the lowered refusal policy, not the entire program or the model-local
// node identities. Structural equality is sufficient, not necessary: a rewrite
// we cannot recognize makes the models incomparable.
func differentialPermit(m *symbolic.Model) string {
	memo := map[*symbolic.Expr]string{nil: ""}
	orders := make(map[string]string)
	var digest func(*symbolic.Expr) string
	digest = func(x *symbolic.Expr) string {
		if h, ok := memo[x]; ok {
			return h
		}
		var value string
		switch x.Op {
		case "field":
			value = m.Fields[x.N].Name
		case "const":
			if labels := m.Enums[x.Type]; labels != nil {
				value = labels[x.N]
			} else {
				value = strconv.FormatInt(x.N, 10)
			}
		case "<", "<=", ">", ">=":
			// Derived Ord observes declaration order even when every
			// constructor in the predicate still has the same name.
			if typ := x.A.Type; m.Enums[typ] != nil {
				if orders[typ] == "" {
					orders[typ] = contract.Fingerprint(m.Enums[typ]...)
				}
				value = orders[typ]
			}
		}
		h := contract.Fingerprint(x.Op, x.Type, value, digest(x.A), digest(x.B), digest(x.C))
		memo[x] = h
		return h
	}
	parts := make([]string, len(m.Events)+1)
	parts[0] = "go4t-discovery-permit-v1"
	for i, name := range m.Events {
		parts[i+1] = contract.Fingerprint(name, digest(m.Permit[i]))
	}
	slices.Sort(parts[1:])
	return contract.Fingerprint(parts...)
}

// Return old -> new indices. Consuming each name once rejects duplicates on
// either side, including identical malformed inputs and retyped fields.
func differentialOrder[T comparable](from, to []T, name func(T) string) []int {
	if len(from) == 0 || len(from) != len(to) {
		return nil
	}
	index := make(map[string]int, len(to))
	for j, x := range to {
		index[name(x)] = j
	}
	order := make([]int, len(from))
	for i, x := range from {
		key := name(x)
		j, ok := index[key]
		if key == "" || !ok || x != to[j] {
			return nil
		}
		order[i] = j
		delete(index, key)
	}
	return order
}

type differentialAxes struct {
	fields, events []int
	labels         map[string][]int
}

func differentialAlign(from, to v.Schema) *differentialAxes {
	if from.Allowed != to.Allowed || from.Permit != to.Permit || len(from.Enums) != len(to.Enums) {
		return nil
	}
	if from.Allowed == "" && from.Permit != "" || from.Allowed != "" && !contract.ValidSHA256(from.Permit) {
		return nil
	}
	label := func(s string) string { return s }
	fields := differentialOrder(from.Fields, to.Fields, func(f v.Field) string { return f.Name })
	events := differentialOrder(from.Events, to.Events, label)
	if fields == nil || events == nil {
		return nil
	}
	labels := map[string][]int{"Bool": {0, 1}}
	for typ, names := range from.Enums {
		switch typ {
		case "", "Bool", "Int":
			return nil
		case "Event":
			if !slices.Equal(names, from.Events) || !slices.Equal(to.Enums[typ], to.Events) {
				return nil
			}
			labels[typ] = events
		default:
			labels[typ] = differentialOrder(names, to.Enums[typ], label)
			if labels[typ] == nil {
				return nil
			}
		}
	}
	for _, f := range from.Fields {
		if f.Type != "Int" && labels[f.Type] == nil {
			return nil
		}
	}
	return &differentialAxes{fields, events, labels}
}

// The caller validates the selection. Keep the index conversions local and
// checked; never mutate the baseline or renormalize a transported equation.
func (a *differentialAxes) transport(from v.Schema, l v.Law) (v.Law, bool) {
	out := v.Law{Kind: l.Kind, Level: l.Level}
	out.Terms = make([]v.Term, len(l.Terms))
	for i, t := range l.Terms {
		if t.Field < 0 || t.Field >= len(a.fields) || from.Fields[t.Field].Type != "Int" {
			return v.Law{}, false
		}
		out.Terms[i] = v.Term{Field: a.fields[t.Field], Coefficient: t.Coefficient}
	}
	slices.SortFunc(out.Terms, func(x, y v.Term) int { return cmp.Compare(x.Field, y.Field) })
	if len(l.Guard) != 0 {
		out.Guard = make([]v.Literal, len(l.Guard))
		for i, g := range l.Guard {
			if g.Field < 0 || g.Field >= len(a.fields) {
				return v.Law{}, false
			}
			values := a.labels[from.Fields[g.Field].Type]
			if g.Value < 0 || g.Value >= int64(len(values)) {
				return v.Law{}, false
			}
			out.Guard[i] = v.Literal{Field: a.fields[g.Field], Value: int64(values[g.Value])}
		}
		slices.SortFunc(out.Guard, func(x, y v.Literal) int { return cmp.Compare(x.Field, y.Field) })
	}
	if l.Kind == v.Balance {
		if len(l.Flow) != len(a.events) {
			return v.Law{}, false
		}
		out.Flow = make([]int64, len(a.events))
		for i, j := range a.events {
			out.Flow[j] = l.Flow[i]
		}
	}
	return out, true
}

func compare(ctx context.Context, from, to v.Schema, l v.Law, check assess) (compareResult, error) {
	r := compareResult{Law: l, Status: "UNKNOWN", Level: "UNKNOWN", Transition: "UNKNOWN"}
	if err := ctx.Err(); err != nil {
		return r, err
	}
	axes := differentialAlign(from, to)
	if axes == nil {
		return compareResult{Law: l, Status: "INCOMPARABLE"}, nil
	}
	fixed, ok := axes.transport(from, l)
	if !ok {
		return r, nil
	}
	r.Law = fixed
	proved, bad, err := check(ctx, fixed)
	if err != nil {
		return r, err
	}
	if bad == nil {
		if proved {
			r.Status, r.Level, r.Transition = "PRESERVED", "PRESERVED", "PRESERVED"
		}
		return r, nil
	}
	r.Status, r.Witness = "LOST", bad
	if len(bad.Events) != 0 {
		// Replay checked every shorter prefix, including the base case.
		r.Level, r.Transition = "PRESERVED", "LOST"
		return r, nil
	}
	r.Level = "LOST"
	// Only unconditional conservation and signed flow have a step theorem
	// independent of the level. Rebase a separate check, never the old claim.
	switch fixed.Kind {
	case v.Conservation, v.Modular, v.Balance:
		fixed.Level = bad.After
		if err := ctx.Err(); err != nil {
			return r, err
		}
		proved, step, err := check(ctx, fixed)
		if err != nil {
			return r, err
		}
		if step != nil && len(step.Events) != 0 {
			r.Transition = "LOST"
		} else if proved {
			r.Transition = "PRESERVED"
		}
	}
	return r, nil
}
