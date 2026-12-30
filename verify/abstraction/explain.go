package abstraction

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Only symbolic columns leave the Facts callback. Their order is source name,
// then first reachable occurrence of a value; no map iteration determines a fit.
type explainField struct {
	name   string
	typ    reflect.Type
	values []string
	ids    []int
}

func (f explainField) boolean() bool { return f.values[0] == "true" || f.values[0] == "false" }

// The record mirror capitalizes the first rune of each source field. Never
// infer a shared enum type from an overlap of observed constructor names.
func explainFieldType(t reflect.Type, path string) reflect.Type {
	for _, part := range strings.Split(path, ".") {
		if t.Kind() != reflect.Struct || part == "" {
			return nil
		}
		r, n := utf8.DecodeRuneInString(part)
		f, ok := t.FieldByName(string(unicode.ToUpper(r)) + part[n:])
		if !ok {
			return nil
		}
		t = f.Type
	}
	if t.PkgPath() == "" || t.Kind() == reflect.Interface {
		return nil
	}
	return t
}

func explainFields[S comparable](ctx context.Context, m Model[S], states []S) ([]explainField, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if m.Facts == nil {
		return nil, nil
	}
	var fields []explainField
	var codes []map[string]int
	for i, state := range states {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		facts := m.Facts(state)
		if i == 0 {
			names := make([]string, 0, len(facts))
			for name := range facts {
				names = append(names, name)
			}
			slices.Sort(names)
			fields = make([]explainField, len(names))
			codes = make([]map[string]int, len(names))
			for j, name := range names {
				fields[j] = explainField{name: name, typ: explainFieldType(reflect.TypeFor[S](), name), ids: make([]int, len(states))}
				codes[j] = make(map[string]int)
			}
		}
		if len(facts) != len(fields) {
			return nil, errors.New("inconsistent abstraction fact fields")
		}
		for j := range fields {
			f := &fields[j]
			v := facts[f.name]
			if v == "" || i != 0 && f.boolean() != (v == "true" || v == "false") {
				return nil, errors.New("missing or inconsistent symbolic abstraction fact")
			}
			id, ok := codes[j][v]
			if !ok {
				id = len(f.values)
				f.values = append(f.values, v)
				codes[j][v] = id
			}
			f.ids[i] = id
		}
	}
	return fields, ctx.Err()
}

func explainBit[B string | []byte](column B, row int) bool { return column[row/8]&(1<<(row%8)) != 0 }

// The checked DAG needs only quotient-sized bit columns. Its inverse image on
// detail rows can be much larger than the certificate cell budget.
func explainColumns(ctx context.Context, a Artifact) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	columns := make([]string, len(a.Certificate.Tests))
	bits := make([]byte, (len(a.Quotient.Rows)+7)/8)
	for k, test := range a.Certificate.Tests {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		clear(bits)
		for i, row := range a.Quotient.Rows {
			if i%1024 == 0 && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			var yes bool
			if test.Kind == "state" {
				yes = row.Label.Equal(*test.Label)
			} else if e, ok := row.Edge(test.Event); ok {
				switch test.Kind {
				case "allowed":
					yes = true
				case "output":
					yes = e.TransitionOutput.Equal(*test.Output)
				case "pre":
					yes = explainBit(columns[test.Child], e.To)
				}
			}
			if yes {
				bits[i/8] |= 1 << (i % 8)
			}
		}
		columns[k] = string(bits)
	}
	return columns, ctx.Err()
}

type explainGuard struct {
	result          Guard
	attempt, reject []bool
}

func explainAttempts(ctx context.Context, req ExplanationRequest, g Graph) (explainGuard, error) {
	if err := ctx.Err(); err != nil {
		return explainGuard{}, err
	}
	q := explainGuard{result: Guard{ExplanationRequest: req, Status: "NO_MATCH"}}
	event := slices.Index(g.Events, req.Event)
	if event < 0 || req.Attempt == req.Reject {
		return q, nil
	}
	q.attempt, q.reject = make([]bool, len(g.Rows)), make([]bool, len(g.Rows))
	var observed bool
	for i, row := range g.Rows {
		if err := ctx.Err(); err != nil {
			return explainGuard{}, err
		}
		e, ok := row.Edge(event)
		if !ok {
			continue
		}
		for _, mark := range e.Marks {
			q.attempt[i] = q.attempt[i] || mark.Name == req.Attempt
			q.reject[i] = q.reject[i] || mark.Name == req.Reject
		}
		if q.reject[i] && !q.attempt[i] {
			return q, nil
		}
		observed = observed || q.attempt[i]
	}
	if observed {
		q.result.Status = ""
	}
	return q, nil
}

// Fit applicability independently of rejection. The condition is constrained
// only where attempted, but count its unguarded errors on the entire domain.
func (q *explainGuard) try(expr string, value func(int) bool) {
	r := &q.result
	guard, condition := r.Guard == "", r.Condition == ""
	wrong := 0
	for i, active := range q.attempt {
		yes := value(i)
		if yes != active {
			guard = false
		}
		if yes != q.reject[i] {
			wrong++
			if active {
				condition = false
			}
		}
		if !guard && !condition {
			return
		}
	}
	if guard {
		r.Guard = expr
	}
	if condition {
		r.Condition, r.UnguardedErrors = expr, wrong
	}
	if r.Guard != "" && r.Condition != "" {
		r.Status, r.Checked = "MATCH", len(q.attempt)
	}
}

// Enumerate one expression at a time. A cut limits candidates considered,
// including misses and ties, not just the number of distinct truth tables.
func explainCandidates[S comparable](ctx context.Context, m Model[S], states []S, p Plan, fields []explainField,
	more func(fit bool) bool, visit func(expr string, value func(int) bool, fit bool)) error {
	type literal struct {
		text  string
		value func(int) bool
	}
	var literals []literal
	auto := p.Auto || len(p.Explain) != 0
	ready := func() bool { return ctx.Err() == nil && more(p.Auto) }
	add := func(text string, value func(int) bool, fit bool) bool {
		for _, term := range [...]literal{{text, value}, {"!" + text, func(i int) bool { return !value(i) }}} {
			if ctx.Err() != nil || !more(fit) {
				return false
			}
			visit(term.text, term.value, fit)
			if auto {
				literals = append(literals, term)
			}
		}
		return true
	}
	for _, name := range p.Predicates {
		if ctx.Err() != nil || !more(true) {
			return ctx.Err()
		}
		values := make([]byte, (len(states)+7)/8)
		for i, state := range states {
			if err := ctx.Err(); err != nil {
				return err
			}
			if m.Predicate(state, name) {
				values[i/8] |= 1 << (i % 8)
			}
		}
		if !add(name+"(s)", func(i int) bool { return explainBit(values, i) }, true) {
			return ctx.Err()
		}
	}
	if !auto {
		return ctx.Err()
	}
	for _, f := range fields {
		if f.boolean() && !add(f.name, func(i int) bool { return f.values[f.ids[i]] == "true" }, p.Auto) {
			return ctx.Err()
		}
	}
	if len(p.Explain) != 0 {
		if !ready() {
			return ctx.Err()
		}
		visit("true", func(int) bool { return true }, false)
		if !ready() {
			return ctx.Err()
		}
		visit("false", func(int) bool { return false }, false)
	}
	compare := func(left, right string, equal func(int) bool) bool {
		if !ready() {
			return false
		}
		visit(left+" == "+right, equal, p.Auto)
		if !ready() {
			return false
		}
		visit(left+" != "+right, func(i int) bool { return !equal(i) }, p.Auto)
		return true
	}
	for j, f := range fields {
		if f.boolean() {
			continue
		}
		for id, v := range f.values {
			if !compare(f.name, v, func(i int) bool { return f.ids[i] == id }) {
				return ctx.Err()
			}
		}
		if f.typ == nil {
			continue
		}
		for _, other := range fields[j+1:] {
			if other.typ == f.typ && !other.boolean() && !compare(f.name, other.name, func(i int) bool {
				return f.values[f.ids[i]] == other.values[other.ids[i]]
			}) {
				return ctx.Err()
			}
		}
	}
	for j, x := range literals {
		for k := (j/2 + 1) * 2; k < len(literals); k++ {
			y := literals[k]
			if !ready() {
				return ctx.Err()
			}
			visit(x.text+" && "+y.text, func(i int) bool { return x.value(i) && y.value(i) }, p.Auto)
			if !ready() {
				return ctx.Err()
			}
			visit(x.text+" || "+y.text, func(i int) bool { return x.value(i) || y.value(i) }, p.Auto)
			// Negating both sides gives the same equality.
			if j%2 == 0 {
				if !ready() {
					return ctx.Err()
				}
				visit(x.text+" == "+y.text, func(i int) bool { return x.value(i) == y.value(i) }, p.Auto)
			}
		}
	}
	return ctx.Err()
}

func explain[S comparable](ctx context.Context, m Model[S], states []S, g Graph, a Artifact, l Limits) (*Diagnostics, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p := a.Plan
	if len(p.Predicates) != 0 && m.Predicate == nil {
		return nil, errors.New("abstraction predicates require a Predicate callback")
	}
	var fields []explainField
	var err error
	if p.Auto || len(p.Explain) != 0 {
		fields, err = explainFields(ctx, m, states)
		if err != nil {
			return nil, err
		}
	}
	d := &Diagnostics{}
	var columns []string
	if p.Auto || len(p.Predicates) != 0 {
		columns, err = explainColumns(ctx, a)
		if err != nil {
			return nil, err
		}
	}
	if p.Auto && len(fields) != 0 {
		d.Fields, err = relevance(ctx, fields, a, columns)
		if err != nil {
			return nil, err
		}
	}
	fits := make(map[string]string, len(columns))
	for _, column := range columns {
		fits[column] = ""
	}
	pendingTests, pendingGuards := len(fits), 0
	guards := make([]explainGuard, len(p.Explain))
	for i, req := range p.Explain {
		guards[i], err = explainAttempts(ctx, req, g)
		if err != nil {
			return nil, err
		}
		if guards[i].result.Status == "" {
			pendingGuards++
		}
	}
	var reps []int
	var bits []byte
	if len(fits) != 0 {
		reps = make([]int, len(a.Quotient.Rows))
		for i, class := range a.Certificate.ClassOf {
			reps[class] = i
		}
		bits = make([]byte, (len(reps)+7)/8)
	}
	more := func(fit bool) bool {
		if pendingGuards == 0 && (!fit || pendingTests == 0) {
			return false
		}
		if l.Predicates > 0 && d.Candidates == l.Predicates {
			d.Bounded = true
			return false
		}
		return true
	}
	visit := func(expr string, value func(int) bool, fit bool) {
		d.Candidates++
		for i := range guards {
			q := &guards[i]
			if q.result.Status == "" {
				q.try(expr, value)
				if q.result.Status == "MATCH" {
					pendingGuards--
				}
			}
		}
		if !fit || pendingTests == 0 {
			return
		}
		// Representatives are only a lookup key. A fit must agree on every
		// concrete member, including the ones not used for that lookup.
		clear(bits)
		for class, i := range reps {
			if value(i) {
				bits[class/8] |= 1 << (class % 8)
			}
		}
		if old, ok := fits[string(bits)]; !ok || old != "" {
			return
		}
		for i, class := range a.Certificate.ClassOf {
			if i != reps[class] && value(i) != explainBit(bits, class) {
				return
			}
		}
		fits[string(bits)] = expr
		pendingTests--
	}
	if err := explainCandidates(ctx, m, states, p, fields, more, visit); err != nil {
		return nil, err
	}
	for _, q := range guards {
		r := q.result
		if r.Status == "" {
			r = Guard{ExplanationRequest: r.ExplanationRequest, Status: "NO_MATCH"}
			if d.Bounded {
				r.Status = "BOUNDED"
			}
		}
		d.Guards = append(d.Guards, r)
	}
	for i, column := range columns {
		if expr := fits[column]; expr != "" {
			d.Fits = append(d.Fits, Fit{Test: i, Expression: expr})
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return d, nil
}
