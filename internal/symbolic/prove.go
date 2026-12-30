package symbolic

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"

	"github.com/reoring/go4t/verify"
	v "github.com/reoring/go4t/verify/symbolic"
)

type PredicateInfo struct {
	Expression string `json:"expression"`
	Origin     string `json:"origin"`
}

type Refinement struct {
	Kind  string          `json:"kind"`
	Path  v.Trace         `json:"path"`
	Width int             `json:"width"`
	Added []PredicateInfo `json:"added,omitempty"`
	At    int             `json:"at"`
}

type Discovery struct {
	Backend     string          `json:"backend"`
	SMTUsed     bool            `json:"smt_used"`
	Predicates  []PredicateInfo `json:"predicates"`
	Refinements []Refinement    `json:"refinements,omitempty"`
	Work        v.Work          `json:"work"`
	Graph       *v.Graph        `json:"-"`
	Trace       *v.Trace        `json:"-"`
}

// Report separates finding a candidate, proving the property, and certifying
// a particular simulation. Discovery metadata is not an input to Route B.
type Report struct {
	Version         int               `json:"version"`
	ProofRoute      string            `json:"proof_route"`
	Verdict         verify.Verdict    `json:"verdict"`
	Reason          string            `json:"reason,omitempty"`
	Subject         string            `json:"subject_sha256,omitempty"`
	Tool            string            `json:"tool"`
	Target          string            `json:"target"`
	Allowed         string            `json:"allowed,omitempty"`
	Alphabet        []string          `json:"alphabet,omitempty"`
	Discovery       Discovery         `json:"discovery"`
	Simulation      Simulation        `json:"simulation"`
	Proof           Proof             `json:"proof"`
	Direct          *Proof            `json:"direct,omitempty"`
	Events          *[]string         `json:"events,omitempty"`
	ProofFile       string            `json:"proof_file,omitempty"`
	Artifacts       map[string]string `json:"sha256,omitempty"`
	ExecutionLength string            `json:"execution_length,omitempty"`
}

func (r *Report) fail(err error) {
	r.Reason = err.Error()
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled), errors.Is(err, v.ErrLimit):
		r.Verdict = verify.Bounded
	case errors.Is(err, ErrUnsupported):
		r.Verdict = verify.Unsupported
	default:
		r.Verdict = verify.Unknown
	}
}

func validateLimits(l v.Limits) error {
	if l.States < 1 || l.Edges < 1 || l.Predicates < 1 || l.Predicates > 64 || l.Candidates < 1 || l.Refinements < 0 || l.Steps < 1 || l.Queries < 0 || l.Proofs < 1 || l.Timeout <= 0 {
		return errors.New("expected positive symbolic limits, at most 64 predicates, nonnegative refinements and SMT queries")
	}
	return nil
}

func newReport(req Request) Report {
	return Report{Version: 1, ProofRoute: "inductive", Target: req.Target, Allowed: req.Allowed, Tool: req.Tool, Discovery: Discovery{Backend: req.Backend, Work: v.Work{Limits: req.Limits}}, Proof: Proof{Backend: "native", Base: "NOT_RUN", Preservation: "NOT_RUN", Consequence: "NOT_RUN"}}
}

// Prove checks a concrete induction certificate even if the selected search
// engine could not certify the precision of its own transition relation.
func Prove(ctx context.Context, req Request) (Report, error) {
	r := newReport(req)
	if err := validateLimits(req.Limits); err != nil {
		return r, err
	}
	if req.Backend != "native" && req.Backend != "hybrid" {
		return r, errors.New("expected native or hybrid backend")
	}
	if req.Backend == "hybrid" {
		if _, err := exec.LookPath("z3"); err != nil {
			r.fail(fmt.Errorf("%w: hybrid discovery requires z3 on PATH", ErrUnsupported))
			return r, nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, req.Limits.Timeout)
	defer cancel()
	m, err := load(ctx, req)
	if err != nil {
		if errors.Is(err, ErrUnsupported) || errors.Is(err, v.ErrLimit) || ctx.Err() != nil {
			r.fail(err)
			return r, nil
		}
		return r, err
	}
	r.Subject, r.Alphabet = m.Subject, m.Events
	p := process{model: m, req: req, report: &r, work: &r.Discovery.Work, attempted: make(map[string]bool)}
	defer func() {
		if p.driver != nil {
			p.driver.Close()
		}
	}()
	if err = p.search(ctx); err != nil {
		r.fail(err)
	}
	r.Discovery.SMTUsed = p.work.Queries > 0
	if r.Verdict == verify.Proved {
		if !r.Proof.Complete() || (req.RequireSimulation && r.Simulation.Verdict != verify.Proved) {
			return Report{}, errors.New("missing symbolic certificate")
		}
		r.ProofFile = m.ProofFile
		r.Artifacts = digests(req.Files, m.ProofFile, r.Proof.Source)
		r.ExecutionLength = "unbounded"
	}
	return r, nil
}

func digests(files map[string][]byte, name string, proof []byte) map[string]string {
	d := make(map[string]string, len(files)+1)
	for n, b := range files {
		d[n] = fmt.Sprintf("%x", sha256.Sum256(b))
	}
	d[name] = fmt.Sprintf("%x", sha256.Sum256(proof))
	return d
}

type process struct {
	model      *Model
	req        Request
	report     *Report
	work       *v.Work
	active     []Predicate
	relational bool
	cuts       []restriction
	driver     Replayer
	attempted  map[string]bool
}

func (p *process) describe(active []Predicate) []PredicateInfo {
	out := make([]PredicateInfo, len(active))
	for i, x := range active {
		text := "!" + p.model.Target + "(s)"
		if i != 0 {
			text = render(p.model, x.Expr, "s")
		}
		out[i] = PredicateInfo{text, x.Origin}
	}
	return out
}

func (p *process) try(ctx context.Context, region string) error {
	if p.attempted[region] || p.report.Proof.Complete() {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.work.Proofs >= p.work.Limits.Proofs {
		return cut("PROOF_LIMIT")
	}
	p.work.Proofs++
	p.attempted[region] = true
	p.report.Proof = certify(ctx, p.model, region)
	p.report.Proof.Backend = "native"
	return ctx.Err()
}

func (p *process) search(ctx context.Context) error {
	m, r := p.model, p.report
	p.active = []Predicate{{simplify(m, m.op("!", "Bool", m.Safe, nil, nil)), "safety"}}
	r.Discovery.Predicates = p.describe(p.active)
	if project(p.active, m.Initial)&1 != 0 {
		_, err := p.concrete(ctx, nil)
		if err == nil && r.Events == nil {
			return errors.New("INCONSISTENT_EVIDENCE: initial safety")
		}
		return err
	}
	// A property may already be inductive. Do not enumerate even the
	// abstract graph unless the additional simulation gate was requested.
	if err := p.try(ctx, m.Target+"(s)"); err != nil {
		return err
	}
	if r.Proof.Complete() && !p.req.RequireSimulation {
		r.Verdict = verify.Proved
		return nil
	}
	direct := r.Proof
	direct.Source = nil
	r.Direct = &direct
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		start := project(p.active, m.Initial)
		result, err := v.Explore(ctx, start, len(p.active), len(m.Events), p.post(p.active, p.relational), p.work)
		if err != nil {
			return err
		}
		r.Discovery.Graph, r.Discovery.Trace = &result.Graph, result.Trace
		if result.Trace == nil {
			return p.finish(ctx, result.Graph)
		}
		actual, err := p.concrete(ctx, result.Trace.Events)
		if err != nil || r.Events != nil {
			return err
		}
		if len(r.Discovery.Refinements) >= p.work.Limits.Refinements {
			return cut("REFINEMENT_LIMIT")
		}
		if err := p.refine(ctx, *result.Trace, actual); err != nil {
			return err
		}
	}
}

func (p *process) finish(ctx context.Context, g v.Graph) error {
	r := p.report
	if !r.Proof.Complete() {
		regions, err := v.Regions(ctx, g, p.work)
		if err != nil {
			return err
		}
		for _, region := range regions {
			text, err := p.region(region)
			if err != nil {
				return err
			}
			if err := p.try(ctx, text); err != nil {
				return err
			}
			if r.Proof.Complete() {
				break
			}
		}
	}
	if !r.Proof.Complete() {
		if r.Proof.Base == "BOUNDED" || r.Proof.Preservation == "BOUNDED" || r.Proof.Consequence == "BOUNDED" {
			return cut("PROOF_LIMIT")
		}
		return fmt.Errorf("PROOF_INCOMPLETE: %s", r.Proof.Reason)
	}
	if p.req.RequireSimulation {
		texts := make([]string, len(p.active))
		for i, pred := range r.Discovery.Predicates {
			texts[i] = pred.Expression
		}
		r.Simulation = simulate(ctx, p.model, texts, g, p.work)
		if r.Simulation.Verdict != verify.Proved {
			if r.Simulation.Verdict == verify.Bounded {
				return cut("SIMULATION_LIMIT")
			}
			return fmt.Errorf("SIMULATION_UNPROVED: %s", r.Simulation.Reason)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	r.Verdict = verify.Proved
	return nil
}

func (p *process) region(region v.Region) (string, error) {
	var formula strings.Builder
	formula.WriteString(p.model.Target + "(s)")
	for _, cube := range region.Forbidden {
		if cube.Value&1 != 0 {
			continue
		}
		// A guarded preimage is itself a conjunction. Push its negation
		// through to the literals so the ordinary checker can short-circuit
		// on control fields before reducing a symbolic integer comparison.
		var simple, other []string
		var add func(*Expr, bool)
		add = func(x *Expr, neg bool) {
			switch {
			case x.Op == "!":
				add(x.A, !neg)
			case x.Op == "&&" && neg || x.Op == "||" && !neg:
				add(x.A, neg)
				add(x.B, neg)
			default:
				text := render(p.model, x, "s")
				if neg {
					text = "!" + text
				}
				if x.Op == "field" {
					simple = append(simple, text)
				} else {
					other = append(other, text)
				}
			}
		}
		for i, pred := range p.active {
			if i != 0 && cube.Known&(1<<i) != 0 {
				add(pred.Expr, cube.Value&(1<<i) != 0)
			}
		}
		clause := append(simple, other...)
		if len(clause) > 0 {
			formula.WriteString(" && (" + strings.Join(clause, " || ") + ")")
			if formula.Len() > 1<<20 {
				return "", cut("REGION_SIZE_LIMIT")
			}
		}
	}
	return formula.String(), nil
}

// Run the concrete word to its first refusal or violation. Keep going past
// a projection mismatch: a different block sequence may be a real failure.
func (p *process) concrete(ctx context.Context, word []int) (Replay, error) {
	if p.driver == nil {
		d, err := newReplayer(ctx, p.model)
		if err != nil {
			return Replay{}, err
		}
		p.driver = d
	}
	run := func(events []int) (Replay, error) {
		if len(events) > p.work.Limits.Steps-p.work.Steps {
			return Replay{}, cut("REPLAY_LIMIT")
		}
		p.work.Steps += len(events)
		return p.driver.Run(ctx, events)
	}
	first, err := run(word)
	if err != nil || first.Unsafe < 0 {
		return first, err
	}
	if first.Unsafe > len(word) || p.report.Proof.Complete() {
		return Replay{}, errors.New("INCONSISTENT_EVIDENCE: violation against proof")
	}
	prefix := word[:first.Unsafe]
	again, err := run(prefix)
	if err != nil {
		return Replay{}, err
	}
	if again.Unsafe != first.Unsafe || again.Refused >= 0 || !slices.EqualFunc(first.States, again.States, slices.Equal[[]int64]) {
		return Replay{}, errors.New("INCONSISTENT_EVIDENCE: first unsafe prefix did not replay")
	}
	events := make([]string, len(prefix))
	for i, e := range prefix {
		events[i] = p.model.Events[e]
	}
	p.report.Verdict, p.report.Events = verify.Counterexample, &events
	return first, nil
}
