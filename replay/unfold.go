package replay

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/verification"
	c "github.com/reoring/go4t/verify/conformance"
	"github.com/reoring/go4t/verify/temporal"
)

// Prepared means the adapter declares an exact finite mapping. No Go
// observation has been made and no implementation verdict follows from it.
const Prepared Outcome = "PREPARED"

// Unfolding binds a command path to a comparison plan (Subject), a pinned
// reference suite and the original progress search and lasso (TraceDigest).
// Only a Prepared unfolding supplies commands to run with Conform.
type Unfolding struct {
	Outcome         Outcome  `json:"outcome"`
	Subject         string   `json:"subject_sha256"`
	SuiteDigest     string   `json:"suite_sha256"`
	ProgressSubject string   `json:"progress_subject_sha256"`
	TraceDigest     string   `json:"trace_sha256"`
	Repeats         int      `json:"repeats"`
	Commands        []string `json:"commands,omitempty"`
}

// Unfold preflights exactly prefix + repeats*loop from the search and its
// confirmed --replay, with independently trusted SuiteDigest and ProgressSubject.
// Each report is limited to 8 MiB; commands and unfolded events to one million
// each. A fixture interrupt must have an explicit command expansion. A hidden
// interleaving or a synthetic deadlock stutter is not a runnable command.
// Pass [][]string{u.Commands} to Conform with the same deterministic plan;
// even a successful comparison tests only that finite execution.
func Unfold[T any](s *c.Suite, plan Plan[T], source, confirmed []byte, commands []string, repeats int) (Unfolding, error) {
	l := loopPlan[T]{s, plan}
	return l.prepare(context.Background(), source, confirmed, commands, repeats)
}

// ConformLoop preflights and runs one finite unfolding under a single timeout.
// It freezes each (row, command) expansion once, before reset. The first result
// describes only the mapping; the second concerns actual Go comparisons. A
// failed preflight never touches the fixture. Neither result proves liveness.
func ConformLoop[T any](ctx context.Context, s *c.Suite, plan Plan[T], adapter Adapter[T], source, confirmed []byte, commands []string, repeats int) (Unfolding, ConformanceResult, error) {
	if ctx == nil || missing(adapter) || plan.Timeout <= 0 {
		return Unfolding{Outcome: Invalid}, ConformanceResult{Outcome: Invalid}, errors.New("conform loop requires a context, adapter and positive timeout")
	}
	ctx, cancel := context.WithTimeout(ctx, plan.Timeout)
	defer cancel()
	l := loopPlan[T]{s, plan}
	u, err := l.prepare(ctx, source, confirmed, commands, repeats)
	if err != nil {
		return u, ConformanceResult{Outcome: u.Outcome, Subject: u.Subject, SuiteDigest: u.SuiteDigest}, err
	}
	r, err := conformPaths(ctx, l.suite, l.plan, adapter, [][]string{u.Commands}, u.Subject)
	return u, r, err
}

type loopPlan[T any] struct {
	suite *c.Suite
	plan  Plan[T]
}

func (l *loopPlan[T]) prepare(ctx context.Context, source, confirmed []byte, commands []string, repeats int) (Unfolding, error) {
	s, plan := l.suite, l.plan
	if err := ctx.Err(); err != nil {
		return Unfolding{Outcome: Inconclusive}, err
	}
	const maxSteps = 1_000_000
	invalid := Unfolding{Outcome: Invalid}
	if repeats <= 0 || repeats > maxSteps || len(commands) > maxSteps || max(len(source), len(confirmed)) > 8<<20 {
		return invalid, errors.New("unfold: invalid repeats or oversized input")
	}
	if !contract.ValidSHA256(plan.ProgressSubject) {
		return invalid, errors.New("unfold: expected a pinned progress subject")
	}
	subject, err := validatePlan(s, plan)
	if err != nil {
		return invalid, err
	}
	r, err := verification.ReadProgressPair(source, confirmed)
	if err != nil {
		return invalid, err
	}
	if r.Subject != plan.ProgressSubject || r.Property != s.Identity.Name || !slices.Equal(r.Alphabet, s.Alphabet) ||
		(r.Contract == nil) != (s.Identity.Contract == "") || r.Contract != nil &&
		(r.Contract.ContractSHA256 != s.Identity.Contract || r.Contract.Tool != s.Identity.Tool) {
		return invalid, errors.New("unfold: progress identity differs from plan or suite")
	}
	// Only progress totalizes terminal rows with a synthetic self-loop.
	var transitions uint64
	for _, row := range s.Rows {
		transitions += uint64(max(1, len(row.Edges)))
	}
	if r.Checked != uint64(len(s.Rows)) || r.Transitions != transitions {
		return invalid, errors.New("unfold: progress graph counts differ from suite")
	}
	w := &r.Witness.Lasso
	if repeats > (maxSteps-len(w.Prefix))/len(w.Loop) {
		return invalid, errors.New("unfold: too many model events")
	}
	entry, err := progressRow(s, 0, w.Prefix)
	if err != nil {
		return invalid, err
	}
	u := Unfolding{
		Outcome: Inconclusive, Subject: subject, SuiteDigest: s.Digest,
		ProgressSubject: r.Subject, TraceDigest: r.TraceDigest, Repeats: repeats,
	}
	if w.Loop[0] == temporal.Terminal {
		if len(s.Rows[entry].Edges) != 0 {
			return invalid, errors.New("unfold: deadlock has an enabled model event")
		}
		return u, fmt.Errorf("unfold: synthetic deadlock: %w", c.ErrUnavailable)
	}
	// In a deterministic graph, one trip returning to the same row proves
	// model closure for every repeat. Equal projected fields do not suffice.
	end, err := progressRow(s, entry, w.Loop)
	if err != nil {
		return invalid, err
	}
	if end != entry {
		return invalid, errors.New("unfold: open model loop")
	}
	path := slices.Clone(commands)
	if plan.Expand != nil {
		// The callback can close over any caller-owned buffers. Retain the
		// validated identity and denominator even if it reuses those buffers.
		l.suite = privateModel(s)
		l.suite.Digest, l.suite.Counts = s.Digest, s.Counts
		l.plan.Commands = slices.Clone(plan.Commands)
	}
	if err := l.match(ctx, path, w, repeats); err != nil {
		if ctx.Err() != nil {
			return u, ctx.Err()
		}
		if errors.Is(err, c.ErrUnavailable) {
			return u, err
		}
		return invalid, err
	}
	u.Outcome, u.Commands = Prepared, path
	return u, nil
}

// Only row identity matters here. Combining checkpoints or cost ceilings
// across the whole lasso would invent a command boundary.
func progressRow(s *c.Suite, from int, events []string) (int, error) {
	for _, event := range events {
		edges := s.Rows[from].Edges
		i := slices.IndexFunc(edges, func(e c.Edge) bool { return s.Alphabet[e.Event] == event })
		if i < 0 {
			return 0, fmt.Errorf("unfold: disabled event %q at row %d", event, from)
		}
		from = edges[i].To
	}
	return from, nil
}

// Compare the stream without allocating the repeated lasso. A grouped
// command may cross the loop entry but cannot skip or append any event.
func (l *loopPlan[T]) match(ctx context.Context, path []string, w *temporal.Lasso, repeats int) error {
	type key struct {
		row int
		cmd string
	}
	type step struct {
		x  Expansion
		to int
	}
	var frozen map[key]step
	if l.plan.Expand != nil {
		frozen = make(map[key]step)
	}
	part := w.Prefix
	from := 0
	for i, cmd := range path {
		if err := ctx.Err(); err != nil {
			return err
		}
		k := key{from, cmd}
		next, ok := frozen[k]
		if !ok {
			x, to, _, err := expandStep(l.suite, l.plan, from, cmd)
			if err != nil {
				return fmt.Errorf("unfold command %d: %w", i, err)
			}
			next = step{x, to}
			if frozen != nil {
				// expandStep already owns Events, but the callback may reuse
				// additional marks and cost storage at the next boundary.
				next.x.Additional = slices.Clone(x.Additional)
				if x.Cost != nil {
					cost := *x.Cost
					next.x.Cost = &cost
				}
				frozen[k] = next
			}
		}
		for _, event := range next.x.Events {
			if len(part) == 0 && repeats > 0 {
				part, repeats = w.Loop, repeats-1
			}
			if len(part) == 0 || event != part[0] {
				return fmt.Errorf("unfold command %d does not map the requested events: %w", i, c.ErrUnavailable)
			}
			part = part[1:]
		}
		from = next.to
	}
	if len(part) != 0 || repeats != 0 {
		return fmt.Errorf("unfold: incomplete event mapping: %w", c.ErrUnavailable)
	}
	if frozen != nil {
		l.plan.Expand = func(row int, cmd string) (Expansion, bool) {
			next, ok := frozen[key{row, cmd}]
			return next.x, ok
		}
	}
	return nil
}
