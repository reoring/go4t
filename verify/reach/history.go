package reach

import (
	"context"
	"fmt"
	"strings"

	"github.com/reoring/go4t/explore"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/observation"
	"github.com/reoring/go4t/verify/temporal"
)

// Monitor observes each admitted transition, even an uncredited attempt or
// stutter. Both callbacks receive the history BEFORE the edge, its source,
// event index and destination. Valid runs first. The model owns the meaning
// of a successful operation, its target, generation and durable memory.
// Callbacks must be pure and terminating. A nil Known means always known.
type Monitor[S, H comparable] struct {
	Scope   string
	Initial func() H
	Update  func(H, S, int, S) H
	Valid   func(H, S, int, S) bool
	Known   func(H) bool
	Facts   []HistoryFact[S, H]
}

// HistoryFact measures a candidate sensor at the reached prefix boundary.
// It is never part of the transition guard or the requirement oracle.
type HistoryFact[S, H comparable] struct {
	Name  string
	Cost  uint64
	Value func(H, S) bool
}

type HistoryWitness struct {
	Events []string `json:"events"`
}

// HistoryPair consists of two independently replayed prefixes with the same
// State. Left is clean, Right has breached Valid at least once. Neither raw
// memory nor private fact values are serialized.
type HistoryPair struct {
	Left  []string `json:"left"`
	Right []string `json:"right"`
}

// Traversal describes the product graph, Status the transition requirement,
// and Projection whether State alone determines the breach bit. A refinement
// can separate every pair without fixing a single invalid transition.
type HistoryReport struct {
	Scope           string              `json:"scope"`
	Traversal       verify.Verdict      `json:"traversal"`
	Reason          string              `json:"reason,omitempty"`
	States          uint64              `json:"states"`
	Edges           uint64              `json:"edges"`
	Taken           uint64              `json:"taken"`
	Status          Status              `json:"status"`
	Witness         *HistoryWitness     `json:"witness,omitempty"`
	UnknownStates   uint64              `json:"unknown_states"`
	UnknownWitness  *HistoryWitness     `json:"unknown_witness,omitempty"`
	Projection      string              `json:"projection"`
	Pairs           []HistoryPair       `json:"pairs,omitempty"`
	PairsBounded    bool                `json:"pairs_bounded,omitempty"`
	Refinement      *observation.Result `json:"refinement,omitempty"`
	RefinementError string              `json:"refinement_error,omitempty"`
}

func (r HistoryReport) Success() bool {
	return r.Traversal == verify.Exhaustive && r.Status == Satisfied && r.UnknownStates == 0
}

type historyProduct[S, H comparable] struct {
	state   S
	memory  H
	breach  bool
	unknown bool // some prefix lacked knowledge, even if memory has since recovered
}

func (h Monitor[S, H]) start(s S) historyProduct[S, H] {
	v := h.Initial()
	return historyProduct[S, H]{state: s, memory: v, unknown: h.Known != nil && !h.Known(v)}
}

func (h Monitor[S, H]) advance(m temporal.Model[S], p historyProduct[S, H], i int) (historyProduct[S, H], bool, bool, bool) {
	next, allowed, taken, consistent := transition(m, p.state, i)
	if !allowed || !consistent {
		return p, allowed, taken, consistent
	}
	// A missing record is neither a grant nor a definite violation. A later
	// known source can still demonstrate a concrete breach after recovery.
	if !p.unknown || h.Known(p.memory) {
		if !h.Valid(p.memory, p.state, i, next) {
			p.breach = true
		}
	}
	p.memory = h.Update(p.memory, p.state, i, next)
	p.state = next
	p.unknown = p.unknown || h.Known != nil && !h.Known(p.memory)
	return p, true, taken, true
}

type historyRow[S, H comparable] struct {
	product historyProduct[S, H]
	parent  int
	event   string
	depth   int
	path    []string // populated only after independent replay
	facts   map[string]bool
}

type historySearch[S, H comparable] struct {
	ctx     context.Context
	model   temporal.Model[S]
	monitor Monitor[S, H]
	index   map[string]int
	rows    []historyRow[S, H]
	problem string
	report  HistoryReport
}

// SearchHistory closes the reachable product in event order, keeping the
// first predecessor of each distinct product, including post-breach states.
// Limits follow explore.Search. A verified violation survives a graph bound;
// absence, observation sufficiency and refinement require known closure.
func SearchHistory[S, H comparable](ctx context.Context, m temporal.Model[S], h Monitor[S, H], limits verify.Limits) HistoryReport {
	failure := func(v verify.Verdict, reason string) HistoryReport {
		return HistoryReport{Scope: h.Scope, Traversal: v, Reason: reason, Status: Unknown, Projection: "UNKNOWN"}
	}
	if ctx == nil || limits.States < 0 || limits.Depth < -1 || limits.Timeout < 0 {
		return failure(verify.Unsupported, "invalid history limits")
	}
	if strings.TrimSpace(h.Scope) == "" || h.Initial == nil || h.Valid == nil || h.Update == nil || len(m.Names) == 0 {
		return failure(verify.Unsupported, "history requires a scope, initial memory, update, check and event alphabet")
	}
	index, err := alphabet(&Plan[S]{}, m)
	if err != nil {
		return failure(verify.Unsupported, err.Error())
	}
	costs := make(map[string]uint64, len(h.Facts))
	for _, field := range h.Facts {
		if strings.TrimSpace(field.Name) == "" || field.Value == nil || field.Cost == 0 || costs[field.Name] != 0 {
			return failure(verify.Unsupported, fmt.Sprintf("invalid or duplicate history fact %q", field.Name))
		}
		costs[field.Name] = field.Cost
	}
	if limits.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limits.Timeout)
		defer cancel()
	}
	x := historySearch[S, H]{ctx: ctx, model: m, monitor: h, index: index}
	r := &x.report
	r.Scope, r.Projection = h.Scope, "UNKNOWN"
	if ctx.Err() == nil {
		x.walk(limits)
	}
	if r.Witness != nil && x.problem == "" && ctx.Err() == nil {
		x.contrasts(costs)
	}
	if x.problem != "" {
		return failure(verify.Unknown, x.problem)
	}
	if err := ctx.Err(); err != nil {
		r.Traversal, r.Reason = verify.Bounded, err.Error()
		r.Refinement, r.RefinementError = nil, ""
	}
	switch {
	case r.Witness != nil:
		r.Status = Violated
	case r.Traversal == verify.Bounded:
		r.Status = Bounded
	case r.Traversal == verify.Exhaustive && r.UnknownStates == 0:
		r.Status = Satisfied
	default:
		r.Status = Unknown
	}
	if len(r.Pairs) != 0 {
		r.Projection = "INSUFFICIENT"
	} else if r.Traversal == verify.Exhaustive && r.UnknownStates == 0 && !r.PairsBounded {
		r.Projection = "SUFFICIENT"
	}
	return *r
}

func (x *historySearch[S, H]) walk(limits verify.Limits) {
	r := &x.report
	indices := make(map[historyProduct[S, H]]int)
	parent, event := -1, ""
	visit := func(p historyProduct[S, H]) bool {
		if x.ctx.Err() != nil || x.problem != "" {
			return false
		}
		row := historyRow[S, H]{product: p, parent: parent, event: event}
		if parent >= 0 {
			row.depth = x.rows[parent].depth + 1
		}
		indices[p] = len(x.rows)
		x.rows = append(x.rows, row)
		if p.unknown {
			r.UnknownStates++
			if r.UnknownWitness == nil {
				path := x.path(len(x.rows)-1, "")
				if !x.confirm(path, p) {
					return false
				}
				r.UnknownWitness = &HistoryWitness{Events: path}
			}
		}
		return true
	}
	step := func(p historyProduct[S, H], name string) historyProduct[S, H] {
		if x.ctx.Err() != nil || x.problem != "" {
			return p
		}
		q, allowed, taken, ok := x.monitor.advance(x.model, p, x.index[name])
		if !ok {
			x.problem = "history enabled/taken disagreement"
			return p
		}
		if !allowed {
			return p
		}
		r.Edges++
		if taken {
			r.Taken++
		}
		parent, event = indices[p], name
		// The edge has been checked even if the state limit prevents the
		// destination from being admitted to the queue.
		if q.breach && r.Witness == nil {
			path := x.path(parent, event)
			if x.confirm(path, q) {
				r.Witness = &HistoryWitness{Events: path}
			}
		}
		return q
	}
	search := explore.Search(x.monitor.start(x.model.Initial), x.model.Names, step, visit, limits)
	r.Traversal, r.Reason, r.States = search.Verdict, search.Reason, uint64(len(x.rows))
}

func (x *historySearch[S, H]) path(at int, last string) []string {
	n := x.rows[at].depth
	if last != "" {
		n++
	}
	path := make([]string, n)
	if last != "" {
		n--
		path[n] = last
	}
	for n > 0 {
		n--
		path[n] = x.rows[at].event
		at = x.rows[at].parent
	}
	return path
}

func (x *historySearch[S, H]) confirm(path []string, want historyProduct[S, H]) bool {
	p := x.monitor.start(x.model.Initial)
	for _, event := range path {
		if x.ctx.Err() != nil {
			return false
		}
		q, allowed, _, ok := x.monitor.advance(x.model, p, x.index[event])
		if !allowed || !ok {
			x.problem = "history transition did not replay"
			return false
		}
		p = q
	}
	if p != want {
		x.problem = "history witness did not replay"
		return false
	}
	return x.ctx.Err() == nil
}
