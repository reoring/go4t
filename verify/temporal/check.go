package temporal

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/reoring/go4t/verify"
)

// Check verifies G(Trigger -> F Goal) over all executions admitted by the
// selected fairness. Callbacks must be deterministic, pure and terminating.
// Depth -1 is unlimited; zero states, edges or timeout means no such limit.
// A suggestion is a separate conditional result, never a premise of Check.
func Check[S comparable](m Model[S], opts Options) Result {
	result := Result{Fairness: opts.Fairness}
	if m.Step == nil || m.Trigger == nil || m.Goal == nil || !valueState(reflect.TypeFor[S]()) {
		return result.failed(fmt.Errorf("%w: expected a value state and step, trigger and goal", errInvalid))
	}
	if opts.States < 0 || opts.Edges < 0 || opts.Depth < -1 || opts.Timeout < 0 || opts.Replay != nil && opts.Suggest {
		return result.failed(fmt.Errorf("%w: invalid bounds or replay with synthesis", errInvalid))
	}
	a, applied, candidates, err := actionSet(m.Names, opts)
	if err != nil {
		return result.failed(err)
	}
	ctx := context.Background()
	if opts.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}
	if opts.Replay != nil {
		w, err := replay(ctx, m, a, applied, *opts.Replay)
		if err != nil {
			return result.failed(err)
		}
		if ctx.Err() != nil {
			return result.failed(ctx.Err())
		}
		result.Verdict = verify.Tested
		if w != nil {
			result.Witness = w
			result.Verdict = verify.Counterexample
		}
		return result
	}
	g, edges, err := build(ctx, m, a, opts)
	result.Checked, result.Transitions = uint64(len(g)), edges
	if err != nil {
		return result.failed(err)
	}
	p, err := pendingPaths(ctx, g)
	if err != nil {
		return result.failed(err)
	}
	// Coverage at the strongest candidate assignment also covers every
	// weakening explored by synthesis. Exact enabledness and totalization
	// make this a consistency check, not another environmental assumption.
	coverageFair := applied
	if opts.Suggest {
		coverageFair.strong |= candidates
		coverageFair.weak &^= coverageFair.strong
	}
	initial, all, err := fairCoverage(ctx, g, coverageFair)
	if err != nil {
		return result.failed(err)
	}
	result.Coverage = &Coverage{FairExecution: initial, Trigger: p.trigger, FairContinuation: all && p.trigger}
	switch {
	case !initial:
		return result.failed(errors.New("NO_FAIR_EXECUTION"))
	case !p.trigger:
		return result.failed(errors.New("UNREACHABLE_TRIGGER"))
	case !all:
		return result.failed(errors.New("NO_FAIR_CONTINUATION"))
	}
	query := func(f fairness) (*Witness, error) {
		c, err := fairCycle(ctx, g, p.pending, f)
		if err != nil || c == nil {
			return nil, err
		}
		l := p.lasso(c, m.Names)
		w, err := replay(ctx, m, a, f, l)
		if err == nil && w == nil {
			return nil, errors.New("temporal counterexample failed concrete replay")
		}
		return w, err
	}
	w, err := query(applied)
	if err != nil {
		return result.failed(err)
	}
	if opts.Suggest {
		// The initial synthesis query is usually identical to the primary
		// question. Do not traverse the graph again in that case.
		result.Suggestion, err = synthesize(ctx, a, candidates, func(f fairness) (*Witness, error) {
			if f == applied {
				return w, nil
			}
			return query(f)
		})
		if err != nil {
			return result.failed(err)
		}
	}
	if ctx.Err() != nil {
		return result.failed(ctx.Err())
	}
	result.Verdict = verify.Exhaustive
	if w != nil {
		result.Verdict = verify.Counterexample
		result.Witness = w
	}
	return result
}

func (r Result) failed(err error) Result {
	r.Suggestion = nil
	r.Reason = err.Error()
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled), errors.Is(err, errLimit):
		r.Verdict = verify.Bounded
	case errors.Is(err, errInvalid):
		r.Verdict = verify.Unsupported
	default:
		r.Verdict = verify.Unknown
	}
	return r
}

// Go's comparable constraint also accepts interfaces, pointers and NaN.
// They do not provide the finite, reflexive value identity needed for loops.
func valueState(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.String:
		return true
	case reflect.Array:
		return valueState(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if !valueState(t.Field(i).Type) {
				return false
			}
		}
		return true
	}
	return false
}

// Bit positions follow source alphabet order, not directive order. Credit
// only needs to be retained for actions queried by this request.
func actionSet(names []string, opts Options) (actions, fairness, uint64, error) {
	a := actions{bits: make([]uint64, len(names))}
	var f fairness
	var candidates uint64
	index := make(map[string]int, len(names))
	for i, name := range names {
		if _, ok := index[name]; ok || name == "" || name == Terminal {
			return a, f, 0, fmt.Errorf("%w: invalid event %q", errInvalid, name)
		}
		index[name] = i
	}
	const (
		weak      = 1
		strong    = 2
		candidate = 4
	)
	mode := make([]byte, len(names))
	for k, group := range [][]string{opts.Fairness.Weak, opts.Fairness.Strong, opts.Candidates} {
		flag := byte(1 << k)
		for _, name := range group {
			i, ok := index[name]
			if !ok || mode[i]&flag != 0 || flag != candidate && mode[i]&(weak|strong) != 0 {
				return a, f, 0, fmt.Errorf("%w: conflicting or unknown action %q", errInvalid, name)
			}
			mode[i] |= flag
		}
	}
	for i, v := range mode {
		if v == 0 {
			continue
		}
		if len(a.names) == 64 {
			return a, f, 0, fmt.Errorf("%w: maximum 64 tracked actions", errInvalid)
		}
		b := bit(len(a.names))
		a.bits[i] = b
		a.names = append(a.names, names[i])
		if v&weak != 0 {
			f.weak |= b
		}
		if v&strong != 0 {
			f.strong |= b
		}
		if v&candidate != 0 {
			candidates |= b
		}
	}
	return a, f, candidates, nil
}

type pathEdge struct{ from, event int }
type paths struct {
	trigger            bool
	pending            []bool
	initial, avoidGoal []pathEdge
}

// First identify a trigger anywhere in the reachable graph. From every
// P && !Q follow edges avoiding Q even when P becomes false. Separate
// predecessors avoid cycles when this suffix re-enters the ordinary prefix.
func pendingPaths(ctx context.Context, g graph) (paths, error) {
	p := paths{pending: make([]bool, len(g)), initial: make([]pathEdge, len(g)), avoidGoal: make([]pathEdge, len(g))}
	var q []int
	for i, n := range g {
		if err := ctx.Err(); err != nil {
			return paths{}, err
		}
		if n.trigger {
			p.trigger = true
			if !n.goal {
				p.pending[i] = true
				q = append(q, i)
			}
		}
		for _, e := range n.edges {
			if e.to != 0 && p.initial[e.to].from == 0 {
				p.initial[e.to] = pathEdge{i + 1, e.event}
			}
		}
	}
	for head := 0; head < len(q); head++ {
		if err := ctx.Err(); err != nil {
			return paths{}, err
		}
		i := q[head]
		for _, e := range g[i].edges {
			if g[e.to].goal || p.pending[e.to] {
				continue
			}
			p.pending[e.to] = true
			p.avoidGoal[e.to] = pathEdge{i + 1, e.event}
			q = append(q, e.to)
		}
	}
	return p, nil
}

func (p paths) lasso(c *cycle, names []string) Lasso {
	l := Lasso{Prefix: []string{}, Loop: make([]string, len(c.events))}
	at := c.at
	for _, links := range [][]pathEdge{p.avoidGoal, p.initial} {
		base := len(l.Prefix)
		for links[at].from != 0 {
			e := links[at]
			l.Prefix = append(l.Prefix, names[e.event])
			at = e.from - 1
		}
		l.PendingFrom = len(l.Prefix) - base
	}
	slices.Reverse(l.Prefix)
	for i, event := range c.events {
		if event == terminalEvent {
			l.Loop[i] = Terminal
		} else {
			l.Loop[i] = names[event]
		}
	}
	return l
}
