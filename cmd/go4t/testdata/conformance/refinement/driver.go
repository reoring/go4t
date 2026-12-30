//go:build ignore

// Compiled beside the emitted models by TestRefinement. This compares two
// finite models; it never runs the Kubernetes controller.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"

	c "github.com/reoring/go4t/cmd/go4t/testdata/conformance"
	"github.com/reoring/go4t/replay"
	"github.com/reoring/go4t/rt"
	"github.com/reoring/go4t/verify"
	api "github.com/reoring/go4t/verify/conformance"
	m "go4trun/model"
)

type refRelation[I, M comparable, C fmt.Stringer, A any] struct {
	name     string
	commands []C
	detail   func() I
	model    func() M
	project  func(I, m.Fault) M
	safeI    func(I) bool
	safeM    func(M) bool
	apply    func(I, C, m.Fault) rt.Tuple2[I, m.Trace]
	beta     func(M, C) []A
	allowed  func(M, A) bool
	step     func(M, A) rt.Tuple2[M, m.Trace]
}

type refReport struct {
	States, Projections, Edges, Stutters, Groups int
	Path                                         []string
	Difference                                   c.Difference
	Replay, Control                              c.Result
}

// Finish planning before running the detail command. Intermediate model
// states must be safe, but only the command boundary has a detail projection.
func (r refRelation[I, M, C, A]) plan(s M, events []A) rt.Tuple2[M, m.Trace] {
	var trace m.Trace
	for _, event := range events {
		if !r.allowed(s, event) {
			panic(fmt.Sprintf("invalid expansion: %s %v", r.name, event))
		}
		next := r.step(s, event)
		s = next.F0
		if !r.safeM(s) {
			panic(fmt.Sprintf("unsafe model step: %s %v", r.name, event))
		}
		if trace.Marks == nil {
			trace.Marks = next.F1.Marks
		} else {
			trace.Marks = append(trace.Marks, next.F1.Marks...)
		}
		trace.Calls += next.F1.Calls
	}
	return rt.Tuple2[M, m.Trace]{F0: s, F1: trace}
}

func (r refRelation[I, M, C, A]) compare(op string, f m.Fault, want rt.Tuple2[M, m.Trace], got rt.Tuple2[I, m.Trace]) c.Difference {
	diff := func(kind, field string) c.Difference {
		return c.Difference{Kind: kind, Field: field, Operation: op}
	}
	p := r.project(got.F0, f)
	if p != want.F0 {
		return diff("projection", r.name)
	}
	if r.safeM(p) && !r.safeI(got.F0) {
		return diff("safety reflection", r.name)
	}
	// Preserve cross-order too: a correct read after a write is too late.
	x, y := want.F1.Marks, got.F1.Marks
	for len(x) > 0 && len(y) > 0 && x[0] == y[0] {
		x, y = x[1:], y[1:]
	}
	if len(x)+len(y) > 0 {
		if len(x) == 0 {
			x = y // undeclared operation, even on a self-loop
		}
		switch x[0] {
		case m.MarkReadPrimary, m.MarkFreshOpen, m.MarkFreshClosed:
			return diff("observation", x[0].String())
		default:
			return diff("effect", x[0].String())
		}
	}
	if got.F1.Calls > want.F1.Calls {
		return diff("cost", "calls")
	}
	return c.Difference{}
}

// Deduplicate only the detail state, and only AFTER comparing the incoming
// edge. In particular a duplicate patch can have an identical successor.
func (r refRelation[I, M, C, A]) search(f m.Fault) refReport {
	type node struct {
		state  I
		parent int
		via    C
	}
	var out refReport
	initial := r.model()
	if !r.safeM(initial) {
		panic("unsafe initial model")
	}
	q := []node{{state: r.detail(), parent: -1}}
	out.Difference = r.compare("initial", f, rt.Tuple2[M, m.Trace]{F0: initial}, rt.Tuple2[I, m.Trace]{F0: q[0].state})
	if out.Difference != (c.Difference{}) {
		return out
	}
	seen := map[I]bool{q[0].state: true}
	projected := make(map[M]bool)
	for i := 0; i < len(q); i++ {
		s := q[i].state
		before := r.project(s, f)
		projected[before] = true
		for _, cmd := range r.commands {
			events := r.beta(before, cmd)
			switch len(events) {
			case 0:
				out.Stutters++
			case 1:
			default:
				out.Groups++
			}
			want := r.plan(before, events)
			got := r.apply(s, cmd, f)
			out.Edges++
			out.Difference = r.compare(cmd.String(), f, want, got)
			if out.Difference != (c.Difference{}) {
				out.Path = []string{cmd.String()}
				for at := i; q[at].parent >= 0; at = q[at].parent {
					out.Path = append(out.Path, q[at].via.String())
				}
				slices.Reverse(out.Path)
				return out
			}
			if !seen[got.F0] {
				seen[got.F0] = true
				q = append(q, node{got.F0, i, cmd})
			}
		}
	}
	out.States, out.Projections = len(q), len(projected)
	return out
}

// Fresh replay uses the emitted detail, never the BFS queue. This is a
// grouped test-owned comparison, not replay.Run's one-to-one contract.
type refFixture[I, C any] struct {
	start  func() I
	apply  func(I, C, m.Fault) rt.Tuple2[I, m.Trace]
	fault  m.Fault
	byName map[string]C
	last   rt.Tuple2[I, m.Trace]
}

func (a *refFixture[I, C]) Reset(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.last = rt.Tuple2[I, m.Trace]{F0: a.start()}
	return nil
}

func (a *refFixture[I, C]) Apply(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd, ok := a.byName[name]
	if !ok {
		return fmt.Errorf("unknown command: %s", name)
	}
	a.last = a.apply(a.last.F0, cmd, a.fault)
	return nil
}

func (a *refFixture[I, C]) Observe(ctx context.Context) (rt.Tuple2[I, m.Trace], error) {
	return a.last, ctx.Err()
}

func (r refRelation[I, M, C, A]) replay(f m.Fault, path []string) c.Result {
	byName := make(map[string]C, len(r.commands))
	for _, cmd := range r.commands {
		byName[cmd.String()] = cmd
	}
	if len(byName) != len(r.commands) {
		panic("duplicate command")
	}
	for _, name := range path {
		if _, ok := byName[name]; !ok {
			return c.Result{Outcome: c.Invalid}
		}
	}
	var a replay.Adapter[rt.Tuple2[I, m.Trace]] = &refFixture[I, C]{start: r.detail, apply: r.apply, fault: f, byName: byName}
	ctx := context.Background()
	want := rt.Tuple2[M, m.Trace]{F0: r.model()}
	for i := 0; ; i++ {
		name := "initial"
		var err error
		if i == 0 {
			err = a.Reset(ctx)
		} else {
			name = path[i-1]
			want = r.plan(want.F0, r.beta(want.F0, byName[name]))
			err = a.Apply(ctx, name)
		}
		if err != nil {
			panic(err)
		}
		got, err := a.Observe(ctx)
		if err != nil {
			panic(err)
		}
		if d := r.compare(name, f, want, got); d != (c.Difference{}) {
			return c.Result{Outcome: c.Diverged, Difference: d, Prefix: i}
		}
		if i == len(path) {
			return c.Result{Outcome: c.Matched, Prefix: i}
		}
	}
}

// Cross-check the public engine against the independent exhaustive fixture.
// The alphabet adapters below only encode inputs and checkpoints, not verdicts.
func (r refRelation[I, M, C, A]) checkAPI(events []A, f m.Fault, expected refReport) {
	label := func(s M) api.Fields { return api.Fields{"projected": fmt.Sprint(s)} }
	project := func(s I) M { return r.project(s, f) }
	marks := func(t m.Trace) ([]api.Mark, *uint64) {
		cost := uint64(t.Calls)
		out := make([]api.Mark, len(t.Marks))
		for i, mark := range t.Marks {
			kind := api.Effect
			switch mark {
			case m.MarkFreshOpen, m.MarkFreshClosed, m.MarkReadPrimary:
				kind = api.Read
			}
			out[i] = api.Mark{Kind: kind, Name: mark.String()}
		}
		return out, &cost
	}
	d := api.Model[I]{
		Initial:     r.detail(),
		Observe:     func(s I) api.Fields { return label(project(s)) },
		Step:        func(s I, i int) I { return r.apply(s, r.commands[i], f).F0 },
		Checkpoints: func(s I, i int, _ I) ([]api.Mark, *uint64) { return marks(r.apply(s, r.commands[i], f).F1) },
	}
	for _, cmd := range r.commands {
		d.Events = append(d.Events, cmd.String())
	}
	a := api.Model[M]{
		Initial: r.model(), Observe: label,
		Allowed:     func(s M, i int) bool { return r.allowed(s, events[i]) },
		Step:        func(s M, i int) M { return r.step(s, events[i]).F0 },
		Checkpoints: func(s M, i int, _ M) ([]api.Mark, *uint64) { return marks(r.step(s, events[i]).F1) },
	}
	for _, e := range events {
		a.Events = append(a.Events, fmt.Sprint(e))
	}
	expand := func(s M, i int) []int {
		var ids []int
		for _, e := range r.beta(s, r.commands[i]) {
			ids = append(ids, slices.Index(a.Events, fmt.Sprint(e)))
		}
		return ids
	}
	got := api.Refine(context.Background(), api.Refinement[I, M]{
		Detail: d, Abstract: a, Project: project, Expand: expand, SafeDetail: r.safeI, SafeAbstract: r.safeM,
	}, api.Limits{Depth: -1, States: 100, Edges: 1000, Steps: 1000})
	if f == m.FaultCorrect {
		if got.Verdict != verify.Exhaustive || got.States != expected.States || got.Transitions != expected.Edges || got.Projections != expected.Projections || got.Stutters != expected.Stutters || got.Groups != expected.Groups {
			panic(fmt.Sprintf("%s public refinement: %+v; expected %+v", r.name, got, expected))
		}
		return
	}
	kind := map[string]string{
		"projection": "PROJECTION_MISMATCH", "safety reflection": "SAFETY_REFLECTION",
		"effect": "UNEXPECTED_EFFECT", "cost": "COST_REGRESSION", "observation": "MISSING_OBSERVATION",
	}[expected.Difference.Kind]
	if f == m.FaultReorderedRead {
		kind = "ORDER_MISMATCH"
	}
	if got.Verdict != verify.Counterexample || got.Path == nil || !slices.Equal(*got.Path, expected.Path) || got.Difference.Kind != kind {
		panic(fmt.Sprintf("%s %s public refinement: %+v; expected %s %v", r.name, f, got, kind, expected.Path))
	}
}

func (r refRelation[I, M, C, A]) run(f m.Fault) refReport {
	out := r.search(f)
	if out.Difference != (c.Difference{}) {
		out.Replay = r.replay(f, out.Path)
		out.Control = r.replay(m.FaultCorrect, out.Path)
	}
	return out
}

// Reach all four CAS inputs, not just four different states. In particular,
// a matching version is possible after a UID change in this finite domain.
func refCheckCAS() {
	step := func(s m.Detail, cmd m.Command) m.Detail {
		return m.DetailStep(s, cmd, m.FaultCorrect).F0
	}
	armed := step(step(step(m.InitialDetail(), m.CommandDelete), m.CommandPass), m.CommandPass)
	for _, tc := range []struct {
		changes             []m.Command
		uid, version, stale bool
	}{
		{nil, true, true, false},
		{[]m.Command{m.CommandChangeUID}, false, true, true},
		{[]m.Command{m.CommandChangeVersion}, true, false, true},
		{[]m.Command{m.CommandChangeUID, m.CommandChangeVersion}, false, false, true},
	} {
		d := armed
		for _, cmd := range tc.changes {
			d = step(d, cmd)
		}
		if !d.Armed || d.UidMatches != tc.uid || d.VersionMatches != tc.version ||
			m.Project(d, m.FaultCorrect).Stale != tc.stale || step(d, m.CommandPatch).Held != tc.stale {
			panic(fmt.Sprintf("wrong release decision after %v", tc.changes))
		}
	}
}

func main() {
	refCheckCAS()
	release := refRelation[m.Detail, m.Release, m.Command, m.Event]{
		name: "release", commands: []m.Command{m.CommandDelete, m.CommandPass, m.CommandChangeUID, m.CommandChangeVersion, m.CommandPatch},
		detail: m.InitialDetail, model: m.InitialRelease, project: m.Project, safeI: m.SafeDetail, safeM: m.SafeRelease,
		apply: m.DetailStep, beta: m.Beta, allowed: m.Allowed, step: m.ReleaseStep,
	}
	worker := refRelation[m.Local, m.Summary, m.Input, m.Input]{
		name: "worker", commands: []m.Input{m.InputWake, m.InputSend, m.InputStop, m.InputSeal, m.InputArrive},
		detail: m.InitialLocal, model: m.InitialSummary, project: func(s m.Local, _ m.Fault) m.Summary { return m.ProjectLocal(s) },
		safeI: m.SafeLocal, safeM: m.SafeSummary, apply: m.LocalStep, beta: m.LocalBeta, allowed: m.Enabled, step: m.SummaryStep,
	}
	results := map[string]refReport{"release": release.run(m.FaultCorrect), "worker": worker.run(m.FaultCorrect)}
	releaseEvents := []m.Event{m.EventBeginDelete, m.EventObservePrimary, m.EventObserveProvider, m.EventClose, m.EventInterfere, m.EventReleasePatch}
	release.checkAPI(releaseEvents, m.FaultCorrect, results["release"])
	worker.checkAPI(worker.commands, m.FaultCorrect, results["worker"])
	for _, f := range []m.Fault{
		m.FaultMissingUID, m.FaultMissingVersion, m.FaultWrongJoin, m.FaultMissingRead, m.FaultReorderedRead,
		m.FaultRedundantRead, m.FaultExtraPatch, m.FaultLostSibling, m.FaultWrongInitial,
	} {
		results[f.String()] = release.run(f)
		release.checkAPI(releaseEvents, f, results[f.String()])
	}
	for _, f := range []m.Fault{m.FaultLostStop, m.FaultLostSeal} {
		results[f.String()] = worker.run(f)
		worker.checkAPI(worker.commands, f, results[f.String()])
	}
	if err := json.NewEncoder(os.Stdout).Encode(results); err != nil {
		panic(err)
	}
}
