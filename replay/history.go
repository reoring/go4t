package replay

import (
	"context"
	"errors"
	"maps"
	"slices"

	c "github.com/reoring/go4t/verify/conformance"
)

// HistoryOptions limits a deterministic search in implementation commands.
// MaxPrefix, MaxSuffix and MaxRuns must be positive. MaxContrasts defaults to
// one. Plan.Timeout covers the whole search, not each replay separately.
type HistoryOptions struct {
	MaxPrefix    int
	MaxSuffix    int
	MaxRuns      int
	MaxContrasts int
	// Facts optionally reads known Boolean facts from the fixture immediately
	// after a matching prefix. It must be read-only, covered by PlanBuild and
	// omit unknowns. Only the returned facts are snapshotted, not the fixture.
	Facts func() map[string]bool
}

// Contrast separates two matched prefixes reaching the same model row.
// Right + Suffix first diverged on its last command. Left + Suffix matched
// unless Refine set LeftDifference: both then diverged on that command with
// different projected outputs, even if the public diagnostics are identical.
// BeforeLeft and BeforeRight are private pre-suffix facts, not evidence.
type Contrast struct {
	Left           []string        `json:"left"`
	Right          []string        `json:"right"`
	Suffix         []string        `json:"suffix"`
	Difference     c.Difference    `json:"difference"`
	LeftDifference *c.Difference   `json:"left_difference,omitempty"`
	BeforeLeft     map[string]bool `json:"-"`
	BeforeRight    map[string]bool `json:"-"`
}

// HistoryResult counts replay attempts, matched prefixes (including reset)
// and pairs compared per common suffix. Bounded means a depth was reached or
// the run or contrast cap stopped the search. No split is INCONCLUSIVE, even
// when every requested comparison matched.
type HistoryResult struct {
	Outcome       Outcome    `json:"outcome"`
	Subject       string     `json:"subject_sha256"`
	SuiteDigest   string     `json:"suite_sha256"`
	Runs          int        `json:"runs"`
	Prefixes      int        `json:"prefixes"`
	Pairs         int        `json:"pairs"`
	Bounded       bool       `json:"bounded"`
	RunBound      bool       `json:"run_bound"`
	ContrastBound bool       `json:"contrast_bound"`
	Contrasts     []Contrast `json:"contrasts"`
}

// Distinguish replays distinct histories from reset, then tries common legal
// suffixes in breadth-first order. It returns at most one shortest separator
// per unordered prefix pair, breaking ties by Plan.Commands. A shared failure
// is not a distinction. Neither a split nor its absence proves conformance.
func Distinguish[T any](ctx context.Context, s *c.Suite, plan Plan[T], adapter Adapter[T], opts HistoryOptions) (HistoryResult, error) {
	out, err := searchHistory[T, struct{}](ctx, s, plan, adapter, nil, RefineOptions{HistoryOptions: opts})
	return out.HistoryResult, err
}

// Only the model's enabled commands can be cached by row. Keep every
// concrete prefix, including self-loops and the empty prefix, distinct.
type historySearch[T, S any] struct {
	*RefineResult
	opts      RefineOptions
	suite     *c.Suite
	plan      Plan[T]
	adapter   Adapter[T]
	snapshots Snapshotter[S]
	edges     map[int][]*conformStep
	prefixes  []historyPrefix[S]
	byRow     map[int][]int
	seen      map[[2]int]bool
}

type historyPrefix[S any] struct {
	path   []*conformStep // includes the reset checkpoint
	before map[string]bool
	token  S
	got    c.Observation
}

type historyReading struct {
	got  c.Observation
	diff c.Difference
}

type historySample struct {
	id int
	historyReading
}

func searchHistory[T, S any](ctx context.Context, s *c.Suite, plan Plan[T], adapter Adapter[T], snapshots Snapshotter[S], opts RefineOptions) (out RefineResult, err error) {
	out.Outcome = Invalid
	if ctx == nil || missing(adapter) {
		return out, errors.New("history search requires a context and adapter")
	}
	if opts.MaxPrefix <= 0 || opts.MaxSuffix <= 0 || opts.MaxRuns <= 0 || opts.MaxContrasts < 0 {
		return out, errors.New("history search requires positive prefix, suffix and run limits and a nonnegative contrast limit")
	}
	subject, err := validatePlan(s, plan)
	if err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(ctx, plan.Timeout)
	defer cancel()
	out.Outcome, out.Subject, out.SuiteDigest = Inconclusive, subject, s.Digest
	if err := ctx.Err(); err != nil {
		return out, err
	}
	plan.Commands = slices.Clone(plan.Commands)
	h := historySearch[T, S]{
		RefineResult: &out, opts: opts, suite: privateModel(s), plan: plan, adapter: adapter, snapshots: snapshots,
		edges: make(map[int][]*conformStep), byRow: make(map[int][]int), seen: make(map[[2]int]bool),
	}
	if snapshots != nil {
		defer func() { err = h.release(context.WithoutCancel(ctx), err) }()
	}
	if err := h.collect(ctx); err != nil || out.RunBound {
		return out, err
	}
	err = h.suffixes(ctx)
	if err != nil && snapshots == nil && out.Outcome != Invalid {
		out.Outcome = Inconclusive
	}
	return out, err
}

// Freeze the expected command boundary once per row for exploration and
// fresh replay alike. Only the resulting projection is needed; no grouped
// command is observed, saved or restored between its constituent events.
func (h *historySearch[T, S]) commands(ctx context.Context, row int) ([]*conformStep, error) {
	if steps, ok := h.edges[row]; ok {
		return steps, nil
	}
	var steps []*conformStep
	if h.plan.Expand == nil {
		// An identity alphabet does not enable every event in every row.
		byName := make(map[string]c.Edge, len(h.suite.Rows[row].Edges))
		for _, e := range h.suite.Rows[row].Edges {
			byName[h.suite.Alphabet[e.Event]] = e
		}
		for _, cmd := range h.plan.Commands {
			if e, ok := byName[cmd]; ok {
				want := c.Observation{State: h.suite.Rows[e.To].State, Marks: e.Marks, Cost: e.Cost}
				steps = append(steps, &conformStep{command: cmd, to: e.To, want: want})
			}
		}
	} else {
		for _, cmd := range h.plan.Commands {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			x, to, want, err := expandStep(h.suite, h.plan, row, cmd)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if errors.Is(err, c.ErrUnavailable) {
				continue
			}
			if err != nil {
				h.Outcome = Invalid
				return nil, err
			}
			steps = append(steps, &conformStep{command: cmd, fault: x.Fault, to: to, want: want})
		}
	}
	h.edges[row] = steps
	return steps, ctx.Err()
}

func (h *historySearch[T, S]) collect(ctx context.Context) error {
	reset := &conformStep{want: c.Observation{State: h.suite.Rows[0].State}}
	if err := h.extend(ctx, nil, reset); err != nil {
		return err
	}
	// Each matching extension grows this queue during traversal.
	for i := 0; i < len(h.prefixes); i++ {
		p := &h.prefixes[i]
		if len(p.path)-1 == h.opts.MaxPrefix || h.snapshots != nil && len(h.prefixes) == h.opts.MaxSnapshots {
			h.Bounded = true
			break // continue with comparisons between the retained prefixes
		}
		steps, err := h.commands(ctx, p.path[len(p.path)-1].to)
		if err != nil {
			return err
		}
		for _, step := range steps {
			if h.snapshots != nil {
				if len(h.prefixes) == h.opts.MaxSnapshots {
					h.Bounded = true
					return nil
				}
				if len(h.byRow[step.to]) == h.opts.MaxConcretePerRow {
					h.Bounded = true
					continue
				}
			}
			if err := h.extend(ctx, p, step); err != nil || h.RunBound {
				return err
			}
		}
	}
	return nil
}

func (h *historySearch[T, S]) extend(ctx context.Context, parent *historyPrefix[S], step *conformStep) error {
	r, err := h.probe(ctx, parent, []*conformStep{step}, false)
	if err != nil || h.RunBound || r.diff.Kind != "" {
		return err
	}
	var p historyPrefix[S]
	if parent != nil {
		p.path = slices.Clip(parent.path)
	}
	p.path = append(p.path, step)
	if h.snapshots != nil {
		p.got = r.freeze(step.want)
	}
	if h.opts.Facts != nil {
		p.before = maps.Clone(h.opts.Facts())
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if h.snapshots != nil {
		h.Saves++
		p.token, err = h.snapshots.Save(ctx)
		if err != nil {
			return err
		}
	}
	// Own the token even if Save canceled the context before returning it.
	h.byRow[step.to] = append(h.byRow[step.to], len(h.prefixes))
	h.prefixes = append(h.prefixes, p)
	h.Prefixes++
	return ctx.Err()
}

// Share a suffix probe across every pair in the group. Extend only members
// that still match, in command and prefix BFS order.
func (h *historySearch[T, S]) suffixes(ctx context.Context) error {
	type group struct {
		row     int
		suffix  []*conformStep
		members []int
	}
	var queue []group
	for row := range h.suite.Rows {
		if members := h.byRow[row]; len(members) > 1 {
			queue = append(queue, group{row: row, members: members})
		}
	}
	for len(queue) != 0 {
		g := queue[0]
		queue[0] = group{}
		queue = queue[1:]
		steps, err := h.commands(ctx, g.row)
		if err != nil {
			return err
		}
		for _, step := range steps {
			next := group{row: step.to, suffix: append(slices.Clip(g.suffix), step)}
			next.members, err = h.compareGroup(ctx, g.members, next.suffix)
			if err != nil || h.ContrastBound || h.RunBound {
				return err
			}
			if len(next.members) > 1 {
				if len(next.suffix) == h.opts.MaxSuffix {
					h.Bounded = true
				} else {
					queue = append(queue, next)
				}
			}
		}
	}
	return ctx.Err()
}

func (h *historySearch[T, S]) compareGroup(ctx context.Context, members []int, suffix []*conformStep) ([]int, error) {
	var matched []int
	var readings []c.Observation
	var failed []historySample
	for i, id := range members {
		r, err := h.probe(ctx, &h.prefixes[id], suffix, false)
		if err != nil || h.RunBound {
			return nil, err
		}
		h.Pairs += i
		if h.snapshots != nil {
			// Confirmation itself can overwrite a borrowed observation.
			r.got = r.freeze(suffix[len(suffix)-1].want)
		}
		current := historySample{id, r}
		if r.diff.Kind != "" {
			for j, good := range matched {
				prior := historySample{id: good}
				if h.snapshots != nil {
					prior.got = readings[j]
				}
				if err := h.separate(ctx, prior, current, suffix); err != nil || h.ContrastBound || h.RunBound {
					return nil, err
				}
			}
		}
		if r.diff.Kind == "" || h.snapshots != nil {
			for _, prior := range failed {
				left, right := current, prior
				if r.diff.Kind != "" {
					left, right = prior, current
				}
				if err := h.separate(ctx, left, right, suffix); err != nil || h.ContrastBound || h.RunBound {
					return nil, err
				}
			}
		}
		if r.diff.Kind == "" {
			matched = append(matched, id)
			if h.snapshots != nil {
				readings = append(readings, r.got)
			}
		} else {
			failed = append(failed, current)
		}
	}
	return matched, nil
}

func (h *historySearch[T, S]) separate(ctx context.Context, left, right historySample, suffix []*conformStep) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	key := [2]int{min(left.id, right.id), max(left.id, right.id)}
	if h.seen[key] || left.diff.Kind != "" && left.equal(right.historyReading) {
		return nil
	}
	if h.snapshots != nil {
		if err := h.confirm(ctx, left, right, suffix); err != nil || h.RunBound {
			return err
		}
	}
	h.seen[key] = true
	a, b := &h.prefixes[left.id], &h.prefixes[right.id]
	pair := Contrast{
		Left: historyLabels(a.path[1:]), Right: historyLabels(b.path[1:]), Suffix: historyLabels(suffix),
		Difference: right.diff, BeforeLeft: a.before, BeforeRight: b.before,
	}
	if left.diff.Kind != "" {
		diff := left.diff
		pair.LeftDifference = &diff
	}
	h.Contrasts = append(h.Contrasts, pair)
	h.Outcome = Diverged
	if len(h.Contrasts) == max(1, h.opts.MaxContrasts) {
		h.Bounded, h.ContrastBound = true, true
	}
	return nil
}

func historyLabels(steps []*conformStep) []string {
	names := make([]string, len(steps))
	for i, step := range steps {
		names[i] = step.command
	}
	return names
}
