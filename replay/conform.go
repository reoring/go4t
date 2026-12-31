package replay

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/verify"
	c "github.com/reoring/go4t/verify/conformance"
)

// Conform compares a test-owned implementation with a pinned transition suite.
// Nil paths requests every suite path, only with identity expansion. Otherwise
// supply one or more command paths; an empty path tests reset alone. Unknown or
// disabled inputs invalidate the request before any reset. Each reachable
// (row, command) expansion is fixed once, before executing any fixture code.
//
// The timeout covers preflight and all paths together. Callbacks must terminate;
// the adapter must honor cancellation, isolate resets and arrange cleanup.
// An Apply error wrapping c.ErrRejected is a divergence. Other execution errors
// or unavailable observations are inconclusive; no operation is retried.
// Only a complete match earns TESTED, for these boundaries only. Commands and
// faults are public labels; neither readbacks nor execution errors enter results.
//
// Traces, commands and faults count attempts. Traversal requires successful
// application; checkpoints and required marks count completed comparisons,
// including the first difference. Reset itself is a checkpoint, not an edge.
func Conform[T any](ctx context.Context, s *c.Suite, plan Plan[T], adapter Adapter[T], paths [][]string) (ConformanceResult, error) {
	subject, err := validatePlan(s, plan)
	if err != nil {
		return ConformanceResult{Outcome: Invalid}, err
	}
	return conformPaths(ctx, s, plan, adapter, paths, subject)
}

// conformPaths also serves unfolded probes with an already validated plan.
func conformPaths[T any](ctx context.Context, s *c.Suite, plan Plan[T], adapter Adapter[T], paths [][]string, subject string) (ConformanceResult, error) {
	r := ConformanceResult{Outcome: Invalid, Subject: subject, SuiteDigest: s.Digest, Coverage: Coverage{Model: s.Counts}}
	if ctx == nil || missing(adapter) {
		return r, errors.New("conformance requires a context and adapter")
	}
	if paths == nil {
		if plan.Expand != nil {
			return r, errors.New("nonidentity expansion requires explicit command paths")
		}
		paths = s.Paths
	}
	if len(paths) == 0 {
		return r, errors.New("conformance requires at least one trace")
	}
	ctx, cancel := context.WithTimeout(ctx, plan.Timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		r.Outcome = Inconclusive
		return r, err
	}
	traces, err := prepareTraces(ctx, s, plan, paths, &r)
	if err != nil {
		if ctx.Err() != nil {
			r.Outcome = Inconclusive
			return r, ctx.Err()
		}
		return r, err
	}
	return executeTraces(ctx, adapter, plan.Project, traces, r, nil)
}

// An optional hook accounts for successfully applied commands, even when
// readback then fails. Resets and rejected inputs are not applications.
func executeTraces[T any](ctx context.Context, adapter Adapter[T], project func(T) (c.Observation, error), traces [][]*conformStep, r ConformanceResult, applied func(*conformStep)) (ConformanceResult, error) {
	r.Outcome = Inconclusive
	for i, trace := range traces {
		for n, step := range trace {
			if err := ctx.Err(); err != nil {
				return r, err
			}
			r.Trace, r.Prefix = i, n
			if n == 0 {
				r.Coverage.Traces++
			} else {
				r.Coverage.Commands++
				if step.fault != "" {
					r.Coverage.Faults++
				}
			}
			_, d, err := executeBoundary(ctx, adapter, project, step, n == 0, &r.Coverage, applied)
			if err != nil {
				return r, err
			}
			if d.Kind != "" {
				r.Outcome, r.Difference = Diverged, d
				return r, nil
			}
		}
	}
	r.Outcome, r.Verdict = Matched, verify.Tested
	return r, nil
}

// History probes run these same command boundaries without attributing edge
// coverage. The projected value is borrowed until the next fixture callback.
func executeBoundary[T any](ctx context.Context, adapter Adapter[T], project func(T) (c.Observation, error), step *conformStep, reset bool, cov *Coverage, applied func(*conformStep)) (c.Observation, c.Difference, error) {
	var err error
	if reset {
		err = adapter.Reset(ctx)
	} else {
		err = adapter.Apply(ctx, step.command)
	}
	if ctx.Err() != nil {
		return c.Observation{}, c.Difference{}, ctx.Err()
	}
	if err != nil {
		if !reset && errors.Is(err, c.ErrRejected) {
			return c.Observation{}, c.Difference{Kind: "INPUT_REJECTED", Operation: step.command, Fault: step.fault}, nil
		}
		return c.Observation{}, c.Difference{}, err
	}
	if !reset && applied != nil {
		applied(step)
	}
	if cov != nil {
		for _, edge := range step.edges {
			if !edge.traversed {
				edge.traversed = true
				cov.Traversed++
			}
		}
	}
	got, d, err := compareBoundary(ctx, adapter, project, step)
	if err == nil && cov != nil {
		step.compared(cov, d.Kind == "")
	}
	return got, d, err
}

func compareBoundary[T any](ctx context.Context, adapter Adapter[T], project func(T) (c.Observation, error), step *conformStep) (c.Observation, c.Difference, error) {
	value, err := adapter.Observe(ctx)
	if err != nil {
		return c.Observation{}, c.Difference{}, err
	}
	if err := ctx.Err(); err != nil {
		return c.Observation{}, c.Difference{}, err
	}
	got, err := project(value)
	if err != nil {
		return c.Observation{}, c.Difference{}, err
	}
	if err := ctx.Err(); err != nil {
		return c.Observation{}, c.Difference{}, err
	}
	d, err := c.Compare(step.want, got)
	if err != nil {
		return c.Observation{}, c.Difference{}, err
	}
	if err := ctx.Err(); err != nil {
		return c.Observation{}, c.Difference{}, err
	}
	if d.Kind == "" {
		return got, d, nil
	}
	// Only unexpected operations are named by the application.
	// Distinguish them for shrinking without copying the name.
	if d.Kind == "UNEXPECTED_EFFECT" || d.Kind == "UNEXPECTED_OBSERVATION" {
		d.Field = contract.Fingerprint(d.Kind, d.Operation)
		d.Operation = step.command
	} else if d.Operation == "" {
		d.Operation = step.command
	}
	d.Fault = step.fault
	return got, d, nil
}

type stepKey struct {
	from int
	name string
}

type edgeProgress struct{ traversed, observed, matched bool }

type conformStep struct {
	command, fault, digest string
	to                     int
	want                   c.Observation
	edges                  []*edgeProgress
}

// Count required marks, not incidental reads or writes by the implementation.
// Grouped commands have a checkpoint but no directly observed model edge.
func (step *conformStep) compared(cov *Coverage, matched bool) {
	cov.Checkpoints++
	for _, m := range step.want.Marks {
		if m.Kind == c.Read {
			cov.Reads++
		} else {
			cov.Effects++
		}
	}
	if len(step.edges) != 1 {
		return
	}
	edge := step.edges[0]
	if !edge.observed {
		edge.observed = true
		cov.Observed++
	}
	if matched && !edge.matched {
		edge.matched = true
		cov.Matched++
	}
}

func prepareTraces[T any](ctx context.Context, s *c.Suite, p Plan[T], paths [][]string, r *ConformanceResult) ([][]*conformStep, error) {
	// Expand may close over any of the caller's buffers, including paths
	// sharing a backing array. Snapshot them before its first invocation.
	if p.Expand != nil {
		if s.Paths != nil {
			s = privateModel(s)
		}
		p.Commands = slices.Clone(p.Commands)
		paths = slices.Clone(paths)
		for i := range paths {
			paths[i] = slices.Clone(paths[i])
		}
	}
	// Identity preflight calls no user code. Keep only the projections
	// visited by this request, rather than copying a graph per history probe.
	states := make(map[int]c.Fields)
	state := func(row int) c.Fields {
		if s.Paths == nil {
			return s.Rows[row].State
		}
		if states[row] == nil {
			states[row] = maps.Clone(s.Rows[row].State)
		}
		return states[row]
	}
	mapped := make(map[stepKey]*edgeProgress)
	traces, err := assembleTraces(ctx, paths, state(0), r, func(from int, cmd string) (*conformStep, error) {
		x, to, want, err := expandStep(s, p, from, cmd)
		if err != nil {
			return nil, err
		}
		want.State = state(to)
		return &conformStep{
			command: cmd, fault: x.Fault, digest: stepDigest(cmd, x),
			to: to, want: want, edges: bindEdges(s, from, x.Events, mapped),
		}, nil
	})
	if err == nil {
		r.Coverage.Mapped = len(mapped)
	}
	return traces, err
}

// The state used for step lookup is a suite row for Conform and a product
// vertex for ConformCommands. The execution and trace protocol are shared.
func assembleTraces(ctx context.Context, paths [][]string, reset c.Fields, r *ConformanceResult, lookup func(int, string) (*conformStep, error)) ([][]*conformStep, error) {
	commands := make(map[stepKey]*conformStep)
	initial := &conformStep{want: c.Observation{State: reset}}
	traces := make([][]*conformStep, len(paths))
	size := len(paths) + 2
	for _, path := range paths {
		size += len(path)
	}
	parts := make([]string, 2, size)
	parts[0], parts[1] = "go4t-conform-trace-v1", r.Subject
	for i, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		from := 0
		traces[i] = make([]*conformStep, len(path)+1)
		traces[i][0] = initial
		parts = append(parts, "") // reset separator; step digests are nonempty
		for j, cmd := range path {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			k := stepKey{from, cmd}
			step := commands[k]
			if step == nil {
				var err error
				step, err = lookup(from, cmd)
				if err != nil {
					if errors.Is(err, c.ErrUnavailable) {
						err = errors.New("unknown or disabled command")
					}
					return nil, fmt.Errorf("trace %d command %d: %w", i, j+1, err)
				}
				commands[k] = step
			}
			traces[i][j+1] = step
			parts = append(parts, step.digest)
			from = step.to
		}
	}
	r.TraceDigest = contract.Fingerprint(parts...)
	return traces, nil
}

// Advance validated the group. Only intermediate row IDs are needed now
// to attribute each reference edge exactly once, independent of grouping.
func bindEdges(s *c.Suite, from int, events []string, mapped map[stepKey]*edgeProgress) []*edgeProgress {
	out := make([]*edgeProgress, len(events))
	for n, event := range events {
		k := stepKey{from, event}
		if mapped[k] == nil {
			mapped[k] = new(edgeProgress)
		}
		out[n] = mapped[k]
		if n+1 < len(events) {
			edges := s.Rows[from].Edges
			idx := slices.IndexFunc(edges, func(e c.Edge) bool { return s.Alphabet[e.Event] == event })
			from = edges[idx].To
		}
	}
	return out
}

// The subject already binds the model's marks and budgets. Include the exact
// prescribed expansion, additional marks and optional tighter limit as well.
func stepDigest(cmd string, x Expansion) string {
	cost := ""
	if x.Cost != nil {
		cost = strconv.FormatUint(*x.Cost, 10)
	}
	parts := make([]string, 0, 4+len(x.Events)+5*len(x.Additional))
	parts = append(parts, cmd, x.Fault, cost, strconv.Itoa(len(x.Events)))
	parts = append(parts, x.Events...)
	for _, m := range x.Additional {
		parts = append(parts, m.Kind, m.Name, m.Target, m.Stage, m.Value)
	}
	return contract.Fingerprint(parts...)
}

// privateModel detaches the validated graph but omits its paths. A validated
// public suite always has paths, so history can reuse this snapshot for its
// explicit probes without copying the entire graph on every reset.
func privateModel(s *c.Suite) *c.Suite {
	out := *s
	out.Paths = nil
	out.Alphabet = slices.Clone(s.Alphabet)
	out.Rows = slices.Clone(s.Rows)
	for i := range out.Rows {
		row := &out.Rows[i]
		row.State = maps.Clone(row.State)
		row.Edges = slices.Clone(row.Edges)
		for j := range row.Edges {
			e := &row.Edges[j]
			e.Marks = slices.Clone(e.Marks)
			if e.Cost != nil {
				cost := *e.Cost
				e.Cost = &cost
			}
		}
	}
	return &out
}
