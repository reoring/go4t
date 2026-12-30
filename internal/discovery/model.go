package discovery

import (
	"context"
	"encoding/binary"
	"slices"

	"github.com/reoring/go4t/internal/symbolic"
	v "github.com/reoring/go4t/verify/discovery"
)

// translation recognizes constant increments without interpreting a finite
// sample as an identity. More general assignments go to the affine finder.
func translation(x *symbolic.Expr, field int) (int64, bool) {
	var d int64
	for x.Op == "+" || x.Op == "-" {
		if x.B.Op == "const" {
			if x.Op == "+" {
				d += x.B.N
			} else {
				d -= x.B.N
			}
			x = x.A
		} else if x.Op == "+" && x.A.Op == "const" {
			d += x.A.N
			x = x.B
		} else {
			return 0, false
		}
	}
	return d, x.Op == "field" && x.N == int64(field)
}

// Project enumeration (not proofs) onto components connected by writes in
// the same event or reads in the same assignment. Read old values throughout.
func analyze(ctx context.Context, m *symbolic.Model, w *v.Work) (*analysis, error) {
	a := &analysis{Model: m, Deltas: make([][]int64, len(m.Events))}
	parent := make([]int, len(m.Fields))
	for i, f := range m.Fields {
		parent[i] = i
		if f.Type == "Int" {
			a.Ints = append(a.Ints, i)
		}
	}
	root := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	for e, row := range m.Next {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if a.Deltas != nil {
			a.Deltas[e] = make([]int64, len(m.Fields))
		}
		if m.Permit[e].Op == "const" && m.Permit[e].N == 0 {
			continue
		}
		first := -1
		connect := func(i int) {
			if first < 0 {
				first = i
			} else {
				parent[root(i)] = root(first)
			}
		}
		seen := make(map[*symbolic.Expr]bool)
		var visit func(*symbolic.Expr)
		visit = func(x *symbolic.Expr) {
			if x == nil || seen[x] {
				return
			}
			seen[x] = true
			if x.Op == "field" && x.Type == "Int" {
				connect(int(x.N))
			}
			visit(x.A)
			visit(x.B)
			visit(x.C)
		}
		for _, i := range a.Ints {
			d, ok := translation(row[i], i)
			if !ok {
				a.Deltas = nil
			} else if a.Deltas != nil {
				a.Deltas[e][i] = d
			}
			if ok && d == 0 {
				continue
			}
			connect(i)
			visit(row[i])
		}
	}
	pos := make(map[int]int)
	for _, i := range a.Ints {
		r := root(i)
		j, ok := pos[r]
		if !ok {
			j = len(a.Groups)
			pos[r] = j
			a.Groups = append(a.Groups, nil)
		}
		a.Groups[j] = append(a.Groups[j], i)
	}
	if err := a.sample(ctx); err != nil {
		return nil, err
	}
	w.Samples = len(a.Samples)
	return a, nil
}

// Sampling is a bounded candidate filter, never evidence for a universal
// property or a counterexample. Cover distinct phases before deeper values.
func (a *analysis) sample(ctx context.Context) error {
	const maxDepth = 5
	maxStates := min(1024, (2<<20)/len(a.Fields))
	if maxStates < 1 {
		return v.ErrLimit
	}
	key := func(s []int64, phase bool) string {
		var b []byte
		for j, x := range s {
			if !phase || a.Fields[j].Type != "Int" {
				b = binary.LittleEndian.AppendUint64(b, uint64(x))
			}
		}
		return string(b)
	}
	a.Samples = []sample{{a.Initial, []int{}}}
	states := map[string]bool{key(a.Initial, false): true}
	phases := map[string]bool{key(a.Initial, true): true}
	queue := []int{0}
	for depth := 0; depth < maxDepth && len(queue) > 0; depth++ {
		var fresh, other []int
		for _, idx := range queue {
			prev := a.Samples[idx]
			for e, row := range a.Next {
				if err := ctx.Err(); err != nil {
					return err
				}
				if a.Permit[e].Value(prev.State) == 0 {
					continue
				}
				s := make([]int64, len(row))
				for j, x := range row {
					s[j] = x.Value(prev.State)
				}
				k := key(s, false)
				if states[k] {
					continue
				}
				states[k] = true
				id := len(a.Samples)
				a.Samples = append(a.Samples, sample{s, append(slices.Clip(prev.Word), e)})
				if len(a.Samples) >= maxStates {
					return nil
				}
				p := key(s, true)
				if !phases[p] {
					phases[p] = true
					fresh = append(fresh, id)
				} else {
					other = append(other, id)
				}
			}
		}
		queue = append(fresh, other...)
	}
	return nil
}
