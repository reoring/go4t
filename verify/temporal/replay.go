package temporal

import (
	"context"
	"fmt"
	"math/bits"
)

// Replay from the concrete initial state, without trusting the graph, its
// enabled masks, or the monitor state from the search.
func replay[S comparable](ctx context.Context, m Model[S], a actions, f fairness, l Lasso) (*Witness, error) {
	events, err := replayEvents(ctx, m.Names, l)
	if err != nil {
		return nil, err
	}
	s := m.Initial
	pending := false
	for i := range len(l.Prefix) + 1 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if i == l.PendingFrom {
			pending = m.Trigger(s)
		}
		if pending && m.Goal(s) {
			pending = false
		}
		if i == len(l.Prefix) {
			break
		}
		next, allowed, _, err := replayStep(ctx, m, s, events[l.Prefix[i]], nil)
		if err != nil || !allowed {
			return nil, err
		}
		s = next
	}

	entry := s
	kind := "LIVELOCK"
	always, ever := ^uint64(0), uint64(0)
	analysis := make([]Analysis, len(a.names))
	var tracked []uint64
	if len(a.names) != 0 {
		tracked = a.bits
	}
	for _, name := range l.Loop {
		event := events[name]
		next, allowed, enabled, err := replayStep(ctx, m, s, event, tracked)
		if err != nil || !allowed {
			return nil, err
		}
		always &= enabled
		ever |= enabled
		if event == terminalEvent {
			// Every remaining step repeats this same synthetic self-loop.
			kind = "DEADLOCK"
			break
		}
		// Credit belongs only to the chosen event, even for parallel no-ops.
		if len(tracked) != 0 && enabled&tracked[event] != 0 {
			analysis[bits.TrailingZeros64(tracked[event])].Taken++
		}
		s = next
		if pending && m.Goal(s) {
			pending = false
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !pending || s != entry {
		return nil, nil
	}
	required := always&f.weak | ever&f.strong
	for i, name := range a.names {
		if required&bit(i) != 0 && analysis[i].Taken == 0 {
			return nil, nil
		}
		analysis[i].Action = name
		switch {
		case always&bit(i) != 0:
			analysis[i].Enabled = "continuous"
		case ever&bit(i) != 0:
			analysis[i].Enabled = "intermittent"
		default:
			analysis[i].Enabled = "never"
		}
	}
	if l.Prefix == nil {
		l.Prefix = []string{}
	}
	return &Witness{Lasso: l, Kind: kind, Analysis: analysis}, nil
}

// Validate the whole trace first. A changed guard may prevent us from ever
// reaching a malformed label, which must not turn bad evidence into a test.
func replayEvents(ctx context.Context, names []string, l Lasso) (map[string]int, error) {
	if l.PendingFrom < 0 || l.PendingFrom > len(l.Prefix) {
		return nil, fmt.Errorf("%w: invalid pending index %d for prefix length %d", errInvalid, l.PendingFrom, len(l.Prefix))
	}
	if len(l.Loop) == 0 {
		return nil, fmt.Errorf("%w: empty loop", errInvalid)
	}
	events := make(map[string]int, len(names)+1)
	events[Terminal] = terminalEvent
	for i, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, exists := events[name]; exists || name == "" {
			return nil, fmt.Errorf("%w: invalid event %q", errInvalid, name)
		}
		events[name] = i
	}
	for _, part := range []struct {
		labels   []string
		terminal bool
	}{{l.Prefix, false}, {l.Loop, l.Loop[0] == Terminal}} {
		for _, label := range part.labels {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if _, ok := events[label]; !ok {
				return nil, fmt.Errorf("%w: unknown event %q", errInvalid, label)
			}
			if (label == Terminal) != part.terminal {
				return nil, fmt.Errorf("%w: %s is valid only in a terminal-only loop", errInvalid, Terminal)
			}
		}
	}
	return events, nil
}

// Prefix steps need no fairness masks. Explicit enabledness still has to
// agree with credit, and a synthetic step requires no allowed event at all.
func replayStep[S comparable](ctx context.Context, m Model[S], s S, event int, tracked []uint64) (next S, allowed bool, enabled uint64, err error) {
	if event != terminalEvent && m.Enabled == nil && len(tracked) == 0 {
		next, allowed, _, err = evaluate(m, s, event)
		if err == nil {
			err = ctx.Err()
		}
		return
	}
	if event == terminalEvent {
		next, allowed = s, true
	}
	for i := range m.Names {
		if err := ctx.Err(); err != nil {
			return s, false, 0, err
		}
		if event != terminalEvent && i != event && m.Enabled == nil && tracked[i] == 0 {
			continue
		}
		dst, ok, credit, err := evaluate(m, s, i)
		if err != nil {
			return s, false, 0, err
		}
		if event == terminalEvent && ok {
			return s, false, 0, fmt.Errorf("%w: %s while %q is allowed", errInvalid, Terminal, m.Names[i])
		}
		if i == event {
			next, allowed = dst, ok
		}
		if credit && len(tracked) != 0 {
			enabled |= tracked[i]
		}
	}
	return next, allowed, enabled, nil
}
