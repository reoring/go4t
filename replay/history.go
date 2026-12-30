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
// Left + Suffix matched; Right + Suffix first diverged on its last command.
// BeforeLeft and BeforeRight are in-memory inputs to Suggest, not evidence.
type Contrast struct {
	Left        []string        `json:"left"`
	Right       []string        `json:"right"`
	Suffix      []string        `json:"suffix"`
	Difference  c.Difference    `json:"difference"`
	BeforeLeft  map[string]bool `json:"-"`
	BeforeRight map[string]bool `json:"-"`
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
	out := HistoryResult{Outcome: Invalid}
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
	s = privateModel(s)
	plan.Commands = slices.Clone(plan.Commands)
	// Keep one prescribed expansion per row and command across all resets.
	// Every edge in a replay has already been generated from the original.
	cache := make(map[int][]historyEdge)
	original := plan
	if plan.Expand != nil {
		plan.Expand = func(row int, cmd string) (Expansion, bool) {
			for _, step := range cache[row] {
				if step.command == cmd {
					return *step.expansion, true
				}
			}
			return Expansion{}, false
		}
	}
	run := func(path []string) (ConformanceResult, error) {
		if err := ctx.Err(); err != nil {
			out.Outcome = Inconclusive
			return ConformanceResult{}, err
		}
		if out.Runs == opts.MaxRuns {
			out.Bounded, out.RunBound = true, true
			return ConformanceResult{}, nil
		}
		out.Runs++
		r, err := conformPaths(ctx, s, plan, adapter, [][]string{path}, subject)
		if err != nil {
			out.Outcome = r.Outcome
		} else if r.Outcome == Diverged && r.Prefix != len(path) {
			out.Outcome = Inconclusive
			err = errors.New("history replay changed a previously matched prefix")
		}
		return r, err
	}

	// Only the model's enabled commands can be cached by row. Every path,
	// including a self-loop and the empty prefix, has its own fresh replay.
	edges := func(row int) ([]historyEdge, error) {
		if commands, ok := cache[row]; ok {
			return commands, nil
		}
		commands, err := historyEdges(ctx, s, original, row)
		if ctx.Err() != nil {
			out.Outcome = Inconclusive
			return nil, ctx.Err()
		}
		if err != nil {
			out.Outcome = Invalid
			return nil, err
		}
		cache[row] = commands
		return commands, nil
	}
	type prefix struct {
		row    int
		path   []string
		before map[string]bool
	}
	var prefixes []prefix
	byRow := make(map[int][]int)
	tryPrefix := func(row int, path []string) error {
		r, err := run(path)
		if err != nil || r.Outcome != Matched {
			return err
		}
		p := prefix{row: row, path: path}
		if opts.Facts != nil {
			p.before = maps.Clone(opts.Facts())
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		byRow[row] = append(byRow[row], len(prefixes))
		prefixes = append(prefixes, p)
		out.Prefixes++
		return nil
	}
	if err := tryPrefix(0, []string{}); err != nil {
		return out, err
	}
	// tryPrefix grows this queue as matching extensions are discovered.
	for i := 0; i < len(prefixes); i++ {
		p := prefixes[i]
		if len(p.path) == opts.MaxPrefix {
			out.Bounded = true
			break // subsequent prefixes have the same depth
		}
		commands, err := edges(p.row)
		if err != nil {
			return out, err
		}
		for _, step := range commands {
			if err := tryPrefix(step.to, append(slices.Clip(p.path), step.command)); err != nil || out.RunBound {
				return out, err
			}
		}
	}

	// One fresh path can be compared with several other paths. Keep every
	// matching prefix in the frontier; never continue through a divergence.
	type group struct {
		row     int
		suffix  []string
		members []int
	}
	var queue []group
	for row := range s.Rows {
		if members := byRow[row]; len(members) > 1 {
			queue = append(queue, group{row: row, members: members})
		}
	}
	seen := make(map[[2]int]bool)
	separate := func(good, bad int, suffix []string, diff c.Difference) bool {
		key := [2]int{min(good, bad), max(good, bad)}
		if seen[key] {
			return false
		}
		seen[key] = true
		left, right := prefixes[good], prefixes[bad]
		out.Contrasts = append(out.Contrasts, Contrast{
			Left: left.path, Right: right.path, Suffix: suffix, Difference: diff,
			BeforeLeft: left.before, BeforeRight: right.before,
		})
		out.Outcome = Diverged
		if len(out.Contrasts) == max(1, opts.MaxContrasts) {
			out.Bounded, out.ContrastBound = true, true
		}
		return out.ContrastBound
	}
	for len(queue) != 0 {
		g := queue[0]
		queue[0] = group{}
		queue = queue[1:]
		commands, err := edges(g.row)
		if err != nil {
			return out, err
		}
		for _, step := range commands {
			next := group{row: step.to, suffix: append(slices.Clip(g.suffix), step.command)}
			type failure struct {
				id   int
				diff c.Difference
			}
			var failed []failure
			for _, id := range g.members {
				r, err := run(slices.Concat(prefixes[id].path, next.suffix))
				if err != nil || out.RunBound {
					return out, err
				}
				out.Pairs += len(next.members) + len(failed)
				if r.Outcome == Matched {
					for _, bad := range failed {
						if separate(id, bad.id, next.suffix, bad.diff) {
							return out, nil
						}
					}
					next.members = append(next.members, id)
				} else if r.Outcome == Diverged {
					for _, good := range next.members {
						if separate(good, id, next.suffix, r.Difference) {
							return out, nil
						}
					}
					failed = append(failed, failure{id, r.Difference})
				}
			}
			if len(next.members) > 1 {
				if len(next.suffix) == opts.MaxSuffix {
					out.Bounded = true
				} else {
					queue = append(queue, next)
				}
			}
		}
	}
	return out, nil
}

type historyEdge struct {
	command   string
	to        int
	expansion *Expansion
}

func historyEdges[T any](ctx context.Context, s *c.Suite, plan Plan[T], row int) ([]historyEdge, error) {
	var enabled []historyEdge
	if plan.Expand == nil {
		// Identity plans declare an alphabet, not that every event is
		// enabled in every row. Advance rejects disabled events as errors.
		byName := make(map[string]int, len(s.Rows[row].Edges))
		for _, edge := range s.Rows[row].Edges {
			byName[s.Alphabet[edge.Event]] = edge.To
		}
		for _, cmd := range plan.Commands {
			if to, ok := byName[cmd]; ok {
				enabled = append(enabled, historyEdge{command: cmd, to: to})
			}
		}
		return enabled, nil
	}
	for _, cmd := range plan.Commands {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		x, to, _, err := expandStep(s, plan, row, cmd)
		if errors.Is(err, c.ErrUnavailable) {
			continue
		}
		if err != nil {
			return nil, err
		}
		// expandStep owns Events; callbacks can reuse the remaining buffers.
		x.Additional = slices.Clone(x.Additional)
		if x.Cost != nil {
			cost := *x.Cost
			x.Cost = &cost
		}
		enabled = append(enabled, historyEdge{cmd, to, &x})
	}
	return enabled, nil
}
