// Package reach measures named state and transition obligations. Observations
// never restrict the graph, and a collection of samples never closes it.
package reach

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

type Kind string

const (
	Reachable           Kind = "reachable"
	Unreachable         Kind = "unreachable"
	Always              Kind = "always"
	AlwaysOrUnreachable Kind = "alwaysOrUnreachable"
	Sometimes           Kind = "sometimes"
	Occurs              Kind = "occurs"
)

type Status string

const (
	Reached     Status = "REACHED"
	Satisfied   Status = "SATISFIED"
	Violated    Status = "VIOLATED"
	Vacuous     Status = "VACUOUS"
	Optional    Status = "VACUOUS_OPTIONAL"
	Tested      Status = "TESTED"
	NotObserved Status = "NOT_OBSERVED"
	Bounded     Status = "BOUNDED"
	Unknown     Status = "UNKNOWN"
)

// Site predicates must be pure and stable over the lifetime of a plan. When
// selects states (edge sources for Occurs); nil selects all. Only Always,
// AlwaysOrUnreachable and Sometimes take a Check. Only Occurs takes an Event.
type Site[S any] struct {
	Name        string
	Kind        Kind
	When, Check func(S) bool
	Event       string
}

type Plan[S any] struct {
	scope  string
	sites  []Site[S]
	groups map[string][]int // "" selects all state sites
}

func NewPlan[S any](scope string, sites ...Site[S]) (*Plan[S], error) {
	if strings.TrimSpace(scope) == "" || len(sites) == 0 {
		return nil, errors.New("reach requires a scope and sites")
	}
	p := &Plan[S]{scope: scope, sites: slices.Clone(sites), groups: make(map[string][]int)}
	seen := make(map[string]bool, len(sites))
	for i, site := range sites {
		if strings.TrimSpace(site.Name) == "" || seen[site.Name] {
			return nil, fmt.Errorf("empty or duplicate reach site %q", site.Name)
		}
		seen[site.Name] = true
		predicate := site.Kind == Always || site.Kind == AlwaysOrUnreachable || site.Kind == Sometimes
		if !predicate && site.Kind != Reachable && site.Kind != Unreachable && site.Kind != Occurs ||
			predicate != (site.Check != nil) || (site.Kind == Occurs) != (site.Event != "") ||
			site.Kind == Occurs && !validEvent(site.Event) {
			return nil, fmt.Errorf("invalid reach site %q", site.Name)
		}
		p.groups[site.Event] = append(p.groups[site.Event], i)
	}
	return p, nil
}

func validEvent(event string) bool {
	return strings.TrimSpace(event) != "" && event != temporal.Terminal
}

// Witness is either a concrete path (empty at the initial state) or a sample
// run and its one-based observation number. Hit is false for a failed Check.
type Witness struct {
	Events      []string `json:"events"`
	Run         string   `json:"run,omitempty"`
	Observation uint64   `json:"observation,omitempty"`
	Hit         bool     `json:"hit"`
}

// An initial-state path must encode as [], but samples have no path at all.
func (w Witness) MarshalJSON() ([]byte, error) {
	type wire Witness
	if w.Events != nil {
		return json.Marshal(wire(w))
	}
	return json.Marshal(struct {
		wire
		Events []string `json:"events,omitempty"`
	}{wire: wire(w)})
}

type Result struct {
	Kind    Kind     `json:"kind"`
	Status  Status   `json:"status"`
	Checks  uint64   `json:"checks"` // observations selected by When
	Hits    uint64   `json:"hits"`   // selected observations passing Check, or credited edges
	Witness *Witness `json:"witness,omitempty"`
}

// Traversal describes coverage only. In particular, an exhaustive traversal
// can demonstrate violations, missing required sites and vacuous checks.
type Report struct {
	Scope     string            `json:"scope"`
	Traversal verify.Verdict    `json:"traversal"`
	Reason    string            `json:"reason,omitempty"`
	States    uint64            `json:"states"`
	Edges     uint64            `json:"edges"`
	Taken     uint64            `json:"taken"`
	Sites     map[string]Result `json:"sites"`
}

// Success requires closure and fulfillment of every non-optional obligation.
func (r Report) Success() bool {
	if r.Traversal != verify.Exhaustive || len(r.Sites) == 0 {
		return false
	}
	for _, site := range r.Sites {
		if site.Status != Reached && site.Status != Satisfied && site.Status != Optional {
			return false
		}
	}
	return true
}

func (r Result) status(v verify.Verdict) Status {
	if v != verify.Exhaustive && v != verify.Tested && v != verify.Bounded {
		return Unknown
	}
	// A positive observation or a concrete violation survives a cutoff. Lack
	// of observations supports an absence claim only after graph closure.
	switch r.Kind {
	case Unreachable:
		if r.Hits != 0 {
			return Violated
		}
	case Always, AlwaysOrUnreachable:
		if r.Checks != r.Hits {
			return Violated
		}
		if r.Checks != 0 && v == verify.Tested {
			return Tested
		}
	default:
		if r.Hits != 0 {
			return Reached
		}
	}
	if v == verify.Bounded {
		return Bounded
	}
	if v == verify.Tested {
		return NotObserved
	}
	switch r.Kind {
	case Reachable, Sometimes, Occurs:
		return Violated // missing existential, without a fabricated failing path
	case Always, AlwaysOrUnreachable:
		if r.Checks == 0 {
			if r.Kind == AlwaysOrUnreachable {
				return Optional
			}
			return Vacuous
		}
	}
	return Satisfied
}

// Prefer the first failure to an earlier successful activation.
func (r Result) wants(hit bool) bool {
	if r.Kind == Always || r.Kind == AlwaysOrUnreachable {
		return r.Witness == nil || r.Witness.Hit && !hit
	}
	return hit && r.Witness == nil
}

// Tracker belongs to one sample run. Use separate trackers for parallel runs.
type Tracker[S any] struct {
	plan                 *Plan[S]
	run                  string
	states, edges, taken uint64
	results              []Result
}

func (p *Plan[S]) Sample(id string) *Tracker[S] {
	t := &Tracker[S]{plan: p, run: id, results: make([]Result, len(p.sites))}
	for i, site := range p.sites {
		t.results[i].Kind = site.Kind
	}
	return t
}

func (t *Tracker[S]) Observe(s S) { t.visit(s, "", false, nil) }

// Edge records an admitted edge, even when not taken. It does not invent a
// state observation before, during, or after the operation.
func (t *Tracker[S]) Edge(before S, event string, taken bool) error {
	if !validEvent(event) {
		return fmt.Errorf("invalid reach event %q", event)
	}
	t.visit(before, event, taken, nil)
	return nil
}

func (site Site[S]) evaluate(s S, taken bool) (enabled, hit bool) {
	if site.When != nil && !site.When(s) {
		return false, false
	}
	if site.Kind == Occurs {
		return true, taken
	}
	return true, site.Check == nil || site.Check(s)
}

func (t *Tracker[S]) visit(s S, event string, taken bool, path func() []string) {
	if event == "" {
		t.states++
	} else {
		t.edges++
		if taken {
			t.taken++
		}
	}
	for _, i := range t.plan.groups[event] {
		enabled, hit := t.plan.sites[i].evaluate(s, taken)
		if !enabled {
			continue
		}
		r := &t.results[i]
		r.Checks++
		if hit {
			r.Hits++
		}
		if r.wants(hit) {
			w := &Witness{Hit: hit}
			if path != nil {
				w.Events = path()
			} else {
				w.Run, w.Observation = t.run, t.states+t.edges
			}
			r.Witness = w
		}
	}
}

func (t *Tracker[S]) report(v verify.Verdict, reason string) Report {
	r := Report{Scope: t.plan.scope, Traversal: v, Reason: reason, States: t.states, Edges: t.edges, Taken: t.taken, Sites: make(map[string]Result, len(t.results))}
	for i, result := range t.results {
		result.Status = result.status(v)
		if result.Status == Unknown {
			result.Witness = nil
		}
		r.Sites[t.plan.sites[i].Name] = result
	}
	return r
}

// Merge snapshots distinct runs of this exact plan. Matching labels alone
// cannot establish that two programs observed the same predicates or scope.
func (p *Plan[S]) Merge(runs ...*Tracker[S]) (Report, error) {
	if len(runs) == 0 {
		return Report{}, errors.New("no reach samples")
	}
	seen := make(map[string]bool, len(runs))
	t := p.Sample("")
	for _, run := range runs {
		if run == nil || run.plan != p || strings.TrimSpace(run.run) == "" || seen[run.run] {
			return Report{}, errors.New("incompatible, unnamed or duplicate reach run")
		}
		seen[run.run] = true
		t.states += run.states
		t.edges += run.edges
		t.taken += run.taken
		for i, src := range run.results {
			dst := &t.results[i]
			dst.Checks += src.Checks
			dst.Hits += src.Hits
			if src.Witness != nil && dst.wants(src.Witness.Hit) {
				w := *src.Witness
				dst.Witness = &w
			}
		}
	}
	return t.report(verify.Tested, ""), nil
}
