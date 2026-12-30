package reach

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/reoring/go4t/explore"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

func alphabet[S comparable](p *Plan[S], m temporal.Model[S]) (map[string]int, error) {
	if m.Step == nil {
		return nil, errors.New("missing reach step")
	}
	index := make(map[string]int, len(m.Names))
	for i, name := range m.Names {
		if _, exists := index[name]; exists || !validEvent(name) {
			return nil, fmt.Errorf("invalid or duplicate reach event %q", name)
		}
		index[name] = i
	}
	for _, site := range p.sites {
		if _, ok := index[site.Event]; site.Kind == Occurs && !ok {
			return nil, fmt.Errorf("unknown reach event %q", site.Event)
		}
	}
	return index, nil
}

// Keep the temporal model's distinction between admission and credit. An
// uncredited edge can still lead to a new state. A disallowed one cannot.
func transition[S comparable](m temporal.Model[S], s S, i int) (next S, allowed, taken, consistent bool) {
	next = s
	allowed = m.Allowed == nil || m.Allowed(s, i)
	if allowed {
		next = m.Step(s, i)
		taken = m.Taken == nil || m.Taken(s, i, next)
	}
	consistent = m.Enabled == nil || m.Enabled(s, i) == taken
	return
}

// Search observes every distinct state and every admitted edge in one BFS,
// then replays the selected witnesses from Initial. Trigger, Goal and fairness
// do not participate. Bounds follow explore.Search (Depth -1 is unlimited).
// Model callbacks must be pure and terminating; cancellation is cooperative.
func Search[S comparable](ctx context.Context, p *Plan[S], m temporal.Model[S], limits verify.Limits) Report {
	t := p.Sample("")
	if limits.Depth < -1 || limits.States < 0 || limits.Timeout < 0 {
		return t.report(verify.Unsupported, "invalid reach limits")
	}
	index, err := alphabet(p, m)
	if err != nil {
		return t.report(verify.Unsupported, err.Error())
	}
	if limits.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limits.Timeout)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return t.report(verify.Bounded, err.Error())
	}

	// explore.Search checks each state on discovery. Only then commit the
	// incoming link, so loops and parallel edges cannot replace predecessors.
	type link struct {
		from  S
		event string
	}
	parents := make(map[S]link)
	var incoming link
	path := func(s S, event string) []string {
		events := []string{}
		if event != "" {
			events = append(events, event)
		}
		for s != m.Initial {
			via := parents[s]
			events = append(events, via.event)
			s = via.from
		}
		slices.Reverse(events)
		return events
	}
	consistent := true
	step := func(s S, event string) S {
		if ctx.Err() != nil {
			return s
		}
		next, allowed, taken, ok := transition(m, s, index[event])
		consistent = consistent && ok
		if allowed {
			incoming = link{s, event}
			t.visit(s, event, taken, func() []string { return path(s, event) })
		}
		return next
	}
	observe := func(s S) bool {
		if ctx.Err() != nil {
			return false
		}
		if s != m.Initial {
			parents[s] = incoming
		}
		t.visit(s, "", false, func() []string { return path(s, "") })
		return true
	}
	search := explore.Search(m.Initial, m.Names, step, observe, limits)
	if !consistent {
		return t.report(verify.Unknown, "reach enabled/taken disagreement")
	}
	for i, result := range t.results {
		if result.Witness == nil {
			continue
		}
		site := p.sites[i]
		if err := replay(ctx, m, index, site, *result.Witness); err != nil && ctx.Err() == nil {
			return t.report(verify.Unknown, fmt.Sprintf("reach witness did not replay at %q: %v", site.Name, err))
		}
	}
	if err := ctx.Err(); err != nil {
		// A cutoff during replay leaves no certified observations. Unlike a
		// depth or state bound, it cannot keep even the positive witnesses.
		return p.Sample("").report(verify.Bounded, err.Error())
	}
	return t.report(search.Verdict, search.Reason)
}

// Recheck confirms a concrete graph witness, not coverage, shortestness or
// the absence of other behavior. A sample observation is not a model path.
func Recheck[S comparable](ctx context.Context, p *Plan[S], m temporal.Model[S], name string, w Witness) error {
	index, err := alphabet(p, m)
	if err != nil {
		return err
	}
	for _, site := range p.sites {
		if site.Name == name {
			return replay(ctx, m, index, site, w)
		}
	}
	return fmt.Errorf("unknown reach site %q", name)
}

func replay[S comparable](ctx context.Context, m temporal.Model[S], index map[string]int, site Site[S], w Witness) error {
	if w.Events == nil || w.Run != "" || w.Observation != 0 || !(Result{Kind: site.Kind}).wants(w.Hit) {
		return errors.New("expected a concrete reach witness")
	}
	state, before := m.Initial, m.Initial
	var taken bool
	for _, event := range w.Events {
		if err := ctx.Err(); err != nil {
			return err
		}
		i, ok := index[event]
		if !ok {
			return fmt.Errorf("unknown reach event %q", event)
		}
		before = state
		var allowed, consistent bool
		state, allowed, taken, consistent = transition(m, before, i)
		if !allowed || !consistent {
			return fmt.Errorf("invalid reach transition %q", event)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if site.Kind == Occurs {
		// A self-loop never discovers a new state. Inspect the final edge and
		// its source, not just the last distinct state in the path.
		if len(w.Events) == 0 || w.Events[len(w.Events)-1] != site.Event || !taken {
			return fmt.Errorf("event %q was not taken", site.Event)
		}
		state = before
	}
	if enabled, hit := site.evaluate(state, taken); !enabled || hit != w.Hit {
		return errors.New("reach observation did not reproduce")
	}
	return ctx.Err()
}
