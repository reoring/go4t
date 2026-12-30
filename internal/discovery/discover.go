package discovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/reoring/go4t/internal/symbolic"
	v "github.com/reoring/go4t/verify/discovery"
	sv "github.com/reoring/go4t/verify/symbolic"
)

type Request struct {
	Files                 map[string][]byte
	Tool, Allowed, Family string
	Limits                v.Limits
	Exceptions, Repairs   bool
	Check, Baseline       *Bundle
	Require               *v.Selection
}

type finding struct {
	Law     v.Law    `json:"law"`
	Formula string   `json:"formula"`
	Status  string   `json:"status"`
	Reach   reach    `json:"reach"`
	Witness *witness `json:"witness,omitempty"`
	Plans   []cost   `json:"pareto,omitempty"`
}
type exception struct {
	hypothesis
	Status  string   `json:"status"`
	Witness *witness `json:"witness"`
}
type Report struct {
	Verdict          string          `json:"verdict"`
	Reason           string          `json:"reason,omitempty"`
	Arithmetic       string          `json:"arithmetic"`
	Subject          string          `json:"subject_sha256,omitempty"`
	Family           string          `json:"family"`
	Laws             []v.Law         `json:"laws"`
	Selection        v.Selection     `json:"selection"`
	Findings         []finding       `json:"findings,omitempty"`
	Comparisons      []compareResult `json:"comparisons,omitempty"`
	Repairs          []repair        `json:"repairs,omitempty"`
	Exceptions       []exception     `json:"exceptions,omitempty"`
	Metrics          v.Work          `json:"metrics"`
	CertificateBytes int             `json:"certificate_bytes"`
	Bundle           *Bundle         `json:"-"`
	recheckDuration  time.Duration
}

// Diagnostics are explicitly not evidence. Keep wall time out of reproducible
// reports and out of the comparison used to choose a proof.
func (r Report) Diagnostics() map[string]any {
	rejected := []finding{}
	witnesses := []any{}
	for _, f := range r.Findings {
		if f.Status != "PROVED" {
			rejected = append(rejected, f)
		}
		if f.Witness != nil || f.Reach.Active != nil {
			witnesses = append(witnesses, f)
		}
	}
	for _, c := range r.Comparisons {
		if c.Witness != nil {
			witnesses = append(witnesses, c)
		}
	}
	metrics := struct {
		v.Work
		Bytes   int           `json:"certificate_bytes"`
		Laws    int           `json:"proved_laws"`
		Recheck time.Duration `json:"recheck_ns"`
		Solver  bool          `json:"external_solver"`
	}{r.Metrics, r.CertificateBytes, len(r.Laws), r.recheckDuration, false}
	return map[string]any{"candidates": r.Findings, "rejected": rejected, "exceptions": r.Exceptions, "metrics": metrics, "witnesses": witnesses, "comparisons": r.Comparisons, "repairs": r.Repairs}
}

func (r Report) Success() bool {
	switch r.Verdict {
	case "DISCOVERED", "NO_LAWS_FOUND", "PROVED", "PRESERVED":
		return true
	}
	return false
}

// One session owns the lazily built Go mirror. Rechecking a proof never
// invokes finders, even when a prior search report is available.
type session struct {
	a      *analysis
	schema v.Schema
	w      *v.Work
	replay symbolic.Replayer
}

func (s *session) close() {
	if s.replay != nil {
		s.replay.Close()
	}
}
func (s *session) inspect(ctx context.Context, l v.Law) (reach, *witness, error) {
	return inspect(ctx, s.a, l, s.w, func() (symbolic.Replayer, error) {
		if s.replay == nil {
			r, err := s.a.OpenReplay(ctx)
			if err != nil {
				return nil, err
			}
			s.replay = r
		}
		return s.replay, nil
	})
}

func Run(ctx context.Context, req Request) (Report, error) {
	r := Report{Arithmetic: "wrapping-int64", Family: req.Family, Laws: []v.Law{}, Metrics: v.Work{Limits: req.Limits}}
	ctx, cancel := context.WithTimeout(ctx, req.Limits.Timeout)
	defer cancel()
	err := r.run(ctx, req)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		switch {
		case errors.Is(err, v.ErrLimit), errors.Is(err, sv.ErrLimit), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			r.Verdict = "BOUNDED"
		case errors.Is(err, symbolic.ErrUnsupported):
			r.Verdict = "UNSUPPORTED"
		default:
			return Report{}, err
		}
		r.Reason = err.Error()
		r.Bundle = nil
		r.Laws = []v.Law{}
		r.Selection.Laws = nil
	}
	return r, nil
}

func (r *Report) run(ctx context.Context, req Request) error {
	m, err := symbolic.LoadTransitions(ctx, req.Files, req.Tool, req.Allowed)
	if err != nil {
		return err
	}
	r.Subject = m.Subject
	r.Selection = v.Selection{Version: 1, Schema: schema(m)}
	if req.Check != nil {
		if err := recheck(ctx, m, req.Tool, req.Files, req.Check); err != nil {
			return err
		}
		r.Selection = req.Check.Evidence.Selection
		r.Laws = r.Selection.Laws
		r.Verdict = "PROVED"
		r.CertificateBytes = len(req.Check.Source)
		return nil
	}
	a, err := analyze(ctx, m, &r.Metrics)
	if err != nil {
		return err
	}
	s := session{a: a, schema: r.Selection.Schema, w: &r.Metrics}
	defer s.close()
	if req.Baseline != nil || req.Require != nil {
		return r.compare(ctx, req, &s)
	}
	candidates, hyps, err := s.find(ctx, req.Family, req.Exceptions)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	for _, l := range candidates {
		f, source, err := s.attempt(ctx, l, len(r.Laws))
		if err != nil {
			return err
		}
		r.Findings = append(r.Findings, f)
		if f.Status != "PROVED" {
			continue
		}
		if buf.Len() > 0 {
			_, body, ok := bytes.Cut(source, []byte("\n"))
			if !ok {
				return errors.New("missing proof package header")
			}
			source = body
		}
		if len(source)+buf.Len()+1 > maxProofBytes {
			return v.ErrLimit
		}
		buf.Write(source)
		buf.WriteByte('\n')
		r.Laws = append(r.Laws, l)
	}
	for _, h := range hyps {
		// An exception to conservation is not a faulty implementation. Require
		// an actual trace against the constant-level hypothesis, not its flow.
		l := h.Law
		l.Flow = nil
		l.Kind = v.Conservation
		_, bad, err := s.inspect(ctx, l)
		if err != nil {
			return err
		}
		if bad != nil && len(bad.Events) > 0 && bad.Events[len(bad.Events)-1] == m.Events[h.Event] {
			r.Exceptions = append(r.Exceptions, exception{h, "HYPOTHESIS", bad})
		}
	}
	r.Selection.Laws = r.Laws
	if len(r.Laws) == 0 {
		r.Verdict = "NO_LAWS_FOUND"
		return nil
	}
	if err := validateSelection(r.Selection); err != nil {
		return err
	}
	start := time.Now()
	if err := checkCertificate(ctx, m, r.Laws, buf.Bytes()); err != nil {
		return fmt.Errorf("rechecking generated law package: %w", err)
	}
	r.recheckDuration = time.Since(start)
	r.Bundle = makeBundle(m, req.Tool, req.Files, r.Selection, buf.Bytes())
	r.CertificateBytes = buf.Len()
	r.Verdict = "DISCOVERED"
	return nil
}

func (s *session) attempt(ctx context.Context, l v.Law, index int) (finding, []byte, error) {
	f := finding{Law: l, Status: "UNKNOWN"}
	if err := validateLaw(s.schema, l); err != nil {
		return f, nil, err
	}
	f.Formula = describe(s.schema, l)
	options, err := plans(ctx, s.a.Model, l, index, s.w)
	if err != nil && !errors.Is(err, errUnproved) {
		return f, nil, err
	}
	if len(options) == 0 || l.Kind == v.Guarded {
		f.Reach, f.Witness, err = s.inspect(ctx, l)
		if err != nil {
			return f, nil, err
		}
		if f.Witness != nil {
			if len(options) != 0 {
				return f, nil, errors.New("INCONSISTENT_EVIDENCE: proved law has reachable violation")
			}
			f.Status = "COUNTEREXAMPLE"
			return f, nil, nil
		}
		if l.Kind == v.Guarded && f.Reach.Active == nil {
			f.Status = "UNWITNESSED"
			return f, nil, nil
		}
	}
	if len(options) == 0 {
		return f, nil, nil
	}
	choices := front(options)
	for _, p := range choices {
		f.Plans = append(f.Plans, p.Cost)
	}
	f.Status = "PROVED"
	return f, choices[0].Source, nil
}

func (s *session) find(ctx context.Context, family string, exceptions bool) ([]v.Law, []hypothesis, error) {
	a, w := s.a, s.w
	enabled := func(name string) bool { return family == "all" || family == name }
	if len(a.Ints) == 0 {
		return nil, nil, fmt.Errorf("%w: no Int fields", symbolic.ErrUnsupported)
	}
	var candidates []v.Law
	if a.Deltas != nil {
		for _, kind := range []string{v.Conservation, v.Modular} {
			if !enabled(kind) {
				continue
			}
			solve := v.Linear
			if kind == v.Modular {
				solve = v.ModularDirections
			}
			rows, err := solve(ctx, a.Deltas, a.Ints, w)
			if err != nil {
				return nil, nil, err
			}
			rows, err = v.Generators(ctx, rows)
			if err != nil {
				return nil, nil, err
			}
			for _, row := range rows {
				candidates = append(candidates, observation(kind, terms(row), a.Initial))
			}
		}
	} else if family == v.Modular || family == v.Balance || exceptions {
		return nil, nil, fmt.Errorf("%w: requested family requires constant increments", symbolic.ErrUnsupported)
	}
	if family == v.Affine || (a.Deltas == nil && (enabled(v.Affine) || family == v.Conservation)) {
		ls, err := affine(ctx, a, w)
		if err != nil {
			return nil, nil, err
		}
		for _, l := range ls {
			if family == v.Conservation {
				l.Kind = v.Conservation
			}
			candidates = append(candidates, l)
		}
	}
	if enabled(v.Guarded) && len(a.Ints) < len(a.Fields) {
		ls, err := guarded(ctx, a, w)
		if err != nil {
			return nil, nil, err
		}
		candidates = append(candidates, ls...)
	}
	var hyps []hypothesis
	if a.Deltas != nil && (enabled(v.Balance) || exceptions) {
		ls, h, err := balances(ctx, a, w, exceptions)
		if err != nil {
			return nil, nil, err
		}
		hyps = h
		if enabled(v.Balance) {
			candidates = append(candidates, ls...)
		}
	}
	return candidates, hyps, nil
}

func lawKey(l v.Law) string { b, _ := json.Marshal(l); return string(b) }

func (s *session) assess(ctx context.Context, l v.Law) (bool, *witness, error) {
	f, source, err := s.attempt(ctx, l, 0)
	if err != nil || f.Status != "PROVED" {
		return false, f.Witness, err
	}
	if err := checkCertificate(ctx, s.a.Model, []v.Law{l}, source); err != nil {
		return false, nil, err
	}
	return true, nil, nil
}

func (r *Report) compare(ctx context.Context, req Request, s *session) error {
	selection := req.Require
	var previous *symbolic.Model
	if b := req.Baseline; b != nil {
		var err error
		previous, err = symbolic.LoadTransitions(ctx, b.Files, req.Tool, b.Evidence.Selection.Schema.Allowed)
		if err != nil {
			return err
		}
		if err := recheck(ctx, previous, req.Tool, b.Files, b); err != nil {
			return err
		}
		selection = &b.Evidence.Selection
	}
	if err := validateSelection(*selection); err != nil {
		return err
	}
	r.Verdict = "PRESERVED"
	var transported []v.Law
	var loss *witness
	for _, l := range selection.Laws {
		result, err := compare(ctx, selection.Schema, s.schema, l, s.assess)
		if err != nil {
			return err
		}
		r.Comparisons = append(r.Comparisons, result)
		if result.Status != "INCOMPARABLE" {
			transported = append(transported, result.Law)
		}
		switch result.Status {
		case "PRESERVED":
			r.Laws = append(r.Laws, result.Law)
		case "LOST":
			r.Verdict = "LOST"
			if loss == nil {
				loss = result.Witness
			}
		case "INCOMPARABLE":
			if r.Verdict != "LOST" {
				r.Verdict = "INCOMPARABLE"
			}
		default:
			if r.Verdict == "PRESERVED" {
				r.Verdict = "UNKNOWN"
			}
		}
	}
	r.Selection.Laws = r.Laws
	if req.Require != nil {
		if r.Verdict == "PRESERVED" {
			r.Verdict = "PROVED"
		}
		return nil
	}
	if req.Repairs && loss != nil && len(loss.Events) > 0 && len(transported) == len(selection.Laws) {
		event := slices.Index(s.a.Events, loss.Events[len(loss.Events)-1])
		var err error
		r.Repairs, err = suggest(ctx, s.a, transported, event, s.w)
		if err != nil {
			return err
		}
	}
	if r.Verdict == "INCOMPARABLE" {
		return nil
	}
	// A missing discovery is never a regression. Only a successful new proof
	// and a replayed counterexample against the previous model establish NEW.
	candidates, _, err := s.find(ctx, req.Family, false)
	if err != nil {
		return err
	}
	known := make(map[string]bool)
	for _, l := range transported {
		known[lawKey(l)] = true
	}
	var old *session
	for _, l := range candidates {
		if known[lawKey(l)] {
			continue
		}
		ok, _, err := s.assess(ctx, l)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if old == nil {
			a, err := analyze(ctx, previous, s.w)
			if err != nil {
				return err
			}
			old = &session{a: a, schema: selection.Schema, w: s.w}
			defer old.close()
		}
		reverse, err := compare(ctx, s.schema, selection.Schema, l, old.assess)
		if err != nil {
			return err
		}
		if reverse.Status == "LOST" {
			reverse.Status = "NEW"
			reverse.Law = l
			r.Comparisons = append(r.Comparisons, reverse)
		}
	}
	return nil
}
