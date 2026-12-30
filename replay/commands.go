package replay

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/verify"
	a "github.com/reoring/go4t/verify/abstraction"
	c "github.com/reoring/go4t/verify/conformance"
)

// Capability describes a finite test fixture, not extra observations of Go.
// Q must be a value made of booleans, integers, strings, structs or arrays.
// Expand is pure and terminating. It uses the pre-command suite row and
// capability only; false refuses the command. Nil means identity by name.
// SuiteDigest must come from a trusted producer. PlanBuild pins the rules.
// Histories are additional complete paths retained on separate resets, even
// when two prefixes reach the same product vertex or quotient class.
type Capability[Q comparable] struct {
	SuiteDigest string
	PlanBuild   string
	Initial     Q
	Commands    []string
	Expand      func(state int, capability Q, command string) (next Q, step Expansion, allowed bool)
	Histories   [][]string
}

// Capability adapts a row-only plan using a single fixture state.
func (p Plan[T]) Capability() Capability[struct{}] {
	cap := Capability[struct{}]{SuiteDigest: p.SuiteDigest, PlanBuild: p.PlanBuild, Commands: p.Commands}
	if p.Expand != nil {
		cap.Expand = func(row int, q struct{}, cmd string) (struct{}, Expansion, bool) {
			x, ok := p.Expand(row, cmd)
			return q, x, ok
		}
	}
	return cap
}

// CommandOrigin identifies an original transition by suite row and event index.
type CommandOrigin struct{ From, Event int }

// CommandEdge targets a product row. Detail is the ordered source word,
// including hidden steps. Expected is checked only at the final boundary.
type CommandEdge struct {
	Command   string
	To        int
	Expansion Expansion
	Detail    []CommandOrigin
	Expected  c.Observation
	event     int
}

// CommandRow is a reachable (suite state, fixture state) pair. Only the
// projection, command domains, ordered marks, budgets and futures determine Class.
type CommandRow[Q comparable] struct {
	State       int
	Capability  Q
	Class       int
	Observation c.Fields
	Edges       []CommandEdge
}

// CommandGeneration concerns the finite product only. Counts.States and
// Transitions describe the product, Classes and Edges its checked quotient.
// No implementation has executed. A cut or invalid product has no Plan.
type CommandGeneration[Q comparable] struct {
	Verdict verify.Verdict  `json:"verdict"`
	Reason  string          `json:"reason,omitempty"`
	Counts  a.Counts        `json:"counts"`
	Plan    *CommandPlan[Q] `json:"-"`
}

// CommandPlan is an opaque, checked, in-memory plan for ConformCommands.
// The first row is the reset point. Accessors return detached review data.
type CommandPlan[Q comparable] struct {
	cap    Capability[Q]
	rows   []CommandRow[Q]
	paths  [][]string
	counts a.Counts
}

func (p *CommandPlan[Q]) Paths() [][]string { return commandPaths(p.paths) }

func commandPaths(paths [][]string) [][]string {
	out := slices.Clone(paths)
	for i := range out {
		out[i] = slices.Clone(out[i])
	}
	return out
}

func (p *CommandPlan[Q]) Rows() []CommandRow[Q] {
	rows := slices.Clone(p.rows)
	for i := range rows {
		rows[i].Observation = maps.Clone(rows[i].Observation)
	}
	for i := range rows {
		rows[i].Edges = slices.Clone(rows[i].Edges)
		for j := range rows[i].Edges {
			e := &rows[i].Edges[j]
			e.Detail = slices.Clone(e.Detail)
			e.Expected.State = rows[e.To].Observation
			e.Expected.Marks = slices.Clone(e.Expected.Marks)
			e.Expansion.Events = slices.Clone(e.Expansion.Events)
			e.Expansion.Additional = slices.Clone(e.Expansion.Additional)
			if e.Expected.Cost != nil {
				cost := *e.Expected.Cost
				e.Expected.Cost = &cost
				if e.Expansion.Cost != nil {
					e.Expansion.Cost = &cost
				}
			}
		}
	}
	return rows
}

// GenerateCommands first closes the reachable product, then checks its
// behavioral quotient. States, Edges and Depth apply to product discovery;
// LiftSteps bounds total emitted commands including access paths and probes.
// Zero is unlimited except Depth (-1 unlimited). No adapter is invoked.
func GenerateCommands[Q comparable](ctx context.Context, suite *c.Suite, cap Capability[Q], limits a.Limits) CommandGeneration[Q] {
	fail := func(err error) CommandGeneration[Q] {
		v := verify.Unsupported
		if errors.Is(err, a.ErrLimit) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			v = verify.Bounded
		}
		return CommandGeneration[Q]{Verdict: v, Reason: err.Error()}
	}
	if ctx == nil || limits.States < 0 || limits.Edges < 0 || limits.Depth < -1 || limits.Timeout < 0 || limits.Certificate < 0 || limits.Predicates < 0 || limits.LiftSteps < 0 {
		return fail(errors.New("invalid command context or limits"))
	}
	if limits.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limits.Timeout)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	if err := suite.Validate(cap.SuiteDigest); err != nil {
		return fail(err)
	}
	if !commandValue(reflect.TypeFor[Q]()) || !contract.ValidBuild(cap.PlanBuild) || len(cap.Commands) == 0 {
		return fail(errors.New("expected a value capability, immutable plan build and commands"))
	}
	if err := validateCommands(suite, cap.Commands, cap.Expand == nil); err != nil {
		return fail(err)
	}
	// Freeze all caller-owned inputs before the first expansion callback.
	cap.Commands = slices.Clone(cap.Commands)
	cap.Histories = commandPaths(cap.Histories)
	p := &CommandPlan[Q]{cap: cap}
	parents, err := p.product(ctx, privateModel(suite), limits)
	if err != nil {
		return fail(err)
	}
	checked := a.Build(ctx, p.model(), a.Plan{}, limits)
	if checked.Verdict != verify.Exhaustive {
		return CommandGeneration[Q]{Verdict: checked.Verdict, Reason: checked.Reason}
	}
	p.counts = checked.Counts
	for i, class := range checked.Artifact.Certificate.ClassOf {
		p.rows[i].Class = class
	}
	if err := p.cover(ctx, parents, checked.Artifact.Quotient, limits.LiftSteps); err != nil {
		return fail(err)
	}
	p.cap.Histories = nil // retained in paths
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	return CommandGeneration[Q]{Verdict: verify.Exhaustive, Counts: p.counts, Plan: p}
}

// comparable also admits mutable references, NaNs and interface map keys.
func commandValue(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Bool, reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	case reflect.Array:
		return commandValue(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if !commandValue(t.Field(i).Type) {
				return false
			}
		}
		return true
	}
	return false
}

type commandParent struct{ from, event, depth int }

func (p *CommandPlan[Q]) product(ctx context.Context, s *c.Suite, limits a.Limits) ([]commandParent, error) {
	type vertex struct {
		state int
		q     Q
	}
	ids := make(map[vertex]int)
	var parents []commandParent
	add := func(v vertex, parent commandParent) {
		ids[v] = len(p.rows)
		parents = append(parents, parent)
		p.rows = append(p.rows, CommandRow[Q]{State: v.state, Capability: v.q, Observation: s.Rows[v.state].State})
	}
	add(vertex{0, p.cap.Initial}, commandParent{})
	edges := 0
	for i := 0; i < len(p.rows); i++ {
		row := p.rows[i]
		for event, cmd := range p.cap.Commands {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			next, x, ok := row.Capability, Expansion{}, false
			if p.cap.Expand != nil {
				next, x, ok = p.cap.Expand(row.State, row.Capability, cmd)
			} else {
				ok = slices.ContainsFunc(s.Rows[row.State].Edges, func(e c.Edge) bool { return s.Alphabet[e.Event] == cmd })
				if ok {
					x.Events = []string{cmd}
				}
			}
			if !ok {
				continue
			}
			if edges == limits.Edges && limits.Edges > 0 || edges == limits.LiftSteps && limits.LiftSteps > 0 {
				return nil, fmt.Errorf("%w: command edge or step limit", a.ErrLimit)
			}
			x, to, want, err := applyExpansion(s, row.State, x)
			if err != nil {
				return nil, fmt.Errorf("product row %d command %q: %w", i, cmd, err)
			}
			// applyExpansion owns the word, joined marks and tightened cost.
			if n := len(x.Additional); n != 0 {
				x.Additional = want.Marks[len(want.Marks)-n:]
			} else {
				x.Additional = nil
			}
			if x.Cost != nil {
				x.Cost = want.Cost
			}
			v := vertex{to, next}
			if _, known := ids[v]; !known {
				if len(p.rows) == limits.States || parents[i].depth == limits.Depth {
					return nil, fmt.Errorf("%w: command state or depth limit", a.ErrLimit)
				}
				add(v, commandParent{i, event, parents[i].depth + 1})
			}
			// Advance has checked all events; keep even repeated intermediate edges.
			at := row.State
			detail := make([]CommandOrigin, len(x.Events))
			for j, name := range x.Events {
				out := s.Rows[at].Edges
				k := slices.IndexFunc(out, func(e c.Edge) bool { return s.Alphabet[e.Event] == name })
				detail[j] = CommandOrigin{at, out[k].Event}
				at = out[k].To
			}
			p.rows[i].Edges = append(p.rows[i].Edges, CommandEdge{Command: cmd, To: ids[v], Expansion: x, Detail: detail, Expected: want, event: event})
			edges++
		}
	}
	return parents, nil
}

func (r CommandRow[Q]) edge(event int) *CommandEdge {
	i, ok := slices.BinarySearchFunc(r.Edges, event, func(e CommandEdge, j int) int { return e.event - j })
	if !ok {
		return nil
	}
	return &r.Edges[i]
}

func (p *CommandPlan[Q]) model() a.Model[int] {
	return a.Model[int]{
		Events:  p.cap.Commands,
		Allowed: func(i, event int) bool { return p.rows[i].edge(event) != nil },
		Step:    func(i, event int) int { return p.rows[i].edge(event).To },
		Label:   func(i int) a.StateLabel { return a.StateLabel{Observation: p.rows[i].Observation} },
		Output: func(i, event, _ int) a.TransitionOutput {
			want := p.rows[i].edge(event).Expected
			return a.TransitionOutput{Marks: want.Marks, Cost: want.Cost}
		},
	}
}
