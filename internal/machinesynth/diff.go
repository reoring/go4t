package machinesynth

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"slices"

	"github.com/reoring/go4t/explore"
	"github.com/reoring/go4t/verify"
)

// DiffReport compares pure machine behavior by constructor name. It does not
// describe wire codes, resource schemas, hidden monitor bits or API effects.
type DiffReport struct {
	Version     int            `json:"version"`
	Profile     string         `json:"profile"`
	Before      DiffInput      `json:"before"`
	After       DiffInput      `json:"after"`
	States      DomainDiff     `json:"states"`
	Events      DomainDiff     `json:"events"`
	Transitions TransitionDiff `json:"transitions"`
	Shared      SharedBehavior `json:"shared"`
	Backward    Compatibility  `json:"backward"`
	Rollback    Compatibility  `json:"rollback"`
}

type DiffInput struct {
	SHA256  string `json:"sha256"`
	Initial string `json:"initial"`
	Search  Counts `json:"search"`
}

type DomainDiff struct {
	Preserved []string `json:"preserved"`
	Added     []string `json:"added"`
	Removed   []string `json:"removed"`
}

type TransitionDiff struct {
	Preserved int                `json:"preserved"`
	Added     int                `json:"added"`
	Removed   int                `json:"removed"`
	Modified  int                `json:"modified"`
	Changes   []TransitionChange `json:"changes"`
}

// A missing destination denotes an absent (state, event) input, not a loop.
type TransitionChange struct {
	State  string `json:"state"`
	Event  string `json:"event"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

type SharedBehavior struct {
	Verdict verify.Verdict `json:"verdict"`
	Pairs   uint64         `json:"pairs"`
	Witness *Difference    `json:"witness,omitempty"`
}

type Compatibility struct {
	Compatible bool        `json:"compatible"`
	Witness    *Difference `json:"witness,omitempty"`
}

// Events is empty for an initial mismatch. An omitted state means that
// version cannot consume the last event of the witness.
type Difference struct {
	Events []string `json:"events"`
	Before string   `json:"before,omitempty"`
	After  string   `json:"after,omitempty"`
}

// CheckedDiff keeps the verified tables for projection checks without
// serializing them as part of the model-only report or synthesizing twice.
type CheckedDiff struct {
	Model         *DiffReport
	Before, After FiniteIR
}

// Diff compares only successful syntheses. Neither an externally supplied
// table nor a partially explored candidate is a valid side of a comparison.
func Diff(ctx context.Context, before, after []byte) (*CheckedDiff, error) {
	var session Session
	a, err := session.requireUnique(ctx, before)
	if err != nil {
		return nil, fmt.Errorf("before: %w", err)
	}
	b := a
	if !bytes.Equal(before, after) {
		b, err = session.requireUnique(ctx, after)
		if err != nil {
			return nil, fmt.Errorf("after: %w", err)
		}
	}
	r, err := compareMachines(a.IR, b.IR)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.Before = DiffInput{fmt.Sprintf("%x", sha256.Sum256(before)), a.IR.Machine.Initial, a.Search}
	r.After = DiffInput{fmt.Sprintf("%x", sha256.Sum256(after)), b.IR.Machine.Initial, b.Search}
	return &CheckedDiff{Model: r, Before: a.IR, After: b.IR}, nil
}

func domainDiff(before, after []string) DomainDiff {
	d := DomainDiff{Preserved: []string{}, Added: []string{}, Removed: []string{}}
	remaining := make(map[string]bool, len(before))
	for _, name := range before {
		remaining[name] = true
	}
	for _, name := range after {
		if remaining[name] {
			delete(remaining, name)
			d.Preserved = append(d.Preserved, name)
		} else {
			d.Added = append(d.Added, name)
		}
	}
	for name := range remaining {
		d.Removed = append(d.Removed, name)
	}
	slices.Sort(d.Preserved)
	slices.Sort(d.Added)
	slices.Sort(d.Removed)
	return d
}

type stepKey struct{ state, event string }
type namedTable map[stepKey]string

func indexRows(ir FiniteIR) namedTable {
	t := make(namedTable, len(ir.Rows))
	for _, row := range ir.Rows {
		t[stepKey{row[0], row[1]}] = row[2]
	}
	return t
}

func transitionDiff(a, b namedTable) TransitionDiff {
	d := TransitionDiff{Changes: []TransitionChange{}}
	for key, old := range a {
		next, exists := b[key]
		switch {
		case !exists:
			d.Removed++
		case next != old:
			d.Modified++
		default:
			d.Preserved++
			continue
		}
		d.Changes = append(d.Changes, TransitionChange{key.state, key.event, old, next})
	}
	for key, next := range b {
		if _, exists := a[key]; !exists {
			d.Added++
			d.Changes = append(d.Changes, TransitionChange{key.state, key.event, "", next})
		}
	}
	slices.SortFunc(d.Changes, func(x, y TransitionChange) int {
		if c := cmp.Compare(x.State, y.State); c != 0 {
			return c
		}
		return cmp.Compare(x.Event, y.Event)
	})
	return d
}

// Only transitions present on both sides participate in product closure.
// A changed row need not be reachable using the shared alphabet.
func compareMachines(before, after FiniteIR) (*DiffReport, error) {
	a, b := indexRows(before), indexRows(after)
	r := &DiffReport{Version: 1, Profile: "history", States: domainDiff(before.Types.State, after.Types.State), Events: domainDiff(before.Types.Event, after.Types.Event), Transitions: transitionDiff(a, b)}
	type pair struct{ left, right string }
	initial := pair{before.Machine.Initial, after.Machine.Initial}
	step := func(p pair, event string) pair {
		return pair{a[stepKey{p.left, event}], b[stepKey{p.right, event}]}
	}
	equal := func(p pair) bool { return p.left == p.right }
	result := explore.Search(initial, r.Events.Preserved, step, equal, verify.Limits{Depth: -1})
	r.Shared = SharedBehavior{Verdict: result.Verdict, Pairs: result.Checked}
	switch result.Verdict {
	case verify.Exhaustive:
	case verify.Counterexample:
		p := initial
		for _, event := range result.Events {
			p = step(p, event)
		}
		if equal(p) {
			return nil, fmt.Errorf("state difference did not replay")
		}
		if result.Events == nil {
			result.Events = []string{}
		}
		r.Shared.Witness = &Difference{result.Events, p.left, p.right}
	default:
		return nil, fmt.Errorf("incomplete product comparison: %s: %s", result.Verdict, result.Reason)
	}
	// A total machine admits every event at its initial state. Thus the
	// first missing event is already a one-step directional witness. Compare
	// it with the shared witness by length, then by constructor spelling.
	direction := func(missing []string) Compatibility {
		w := r.Shared.Witness
		if len(missing) > 0 && (w == nil || len(w.Events) > 1 || len(w.Events) == 1 && missing[0] < w.Events[0]) {
			p := step(initial, missing[0])
			w = &Difference{[]string{missing[0]}, p.left, p.right}
		}
		return Compatibility{Compatible: w == nil, Witness: w}
	}
	r.Backward = direction(r.Events.Removed)
	r.Rollback = direction(r.Events.Added)
	return r, nil
}
