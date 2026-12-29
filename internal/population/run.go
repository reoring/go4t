package population

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"slices"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
	engine "github.com/reoring/go4t/verify/population"
)

//go:embed lifting.gt.tmpl
var lifting string

type Scope struct {
	Population      string `json:"population"`
	Size            int    `json:"size,omitempty"`
	Minimum         int    `json:"minimum_size,omitempty"`
	Symmetry        bool   `json:"symmetry,omitempty"`
	ExecutionLength string `json:"execution_length,omitempty"`
}

type Report struct {
	engine.Result
	Scope          Scope             `json:"scope"`
	Model          *Model            `json:"model,omitempty"`
	Subject        string            `json:"subject_sha256,omitempty"`
	Tool           string            `json:"tool"`
	Candidates     int               `json:"candidates,omitempty"`
	Selection      *engine.Selection `json:"selection,omitempty"`
	Selected       []engine.Helper   `json:"selected,omitempty"`
	DiagnosticSize int               `json:"diagnostic_size,omitempty"`
	Diagnostic     *engine.Result    `json:"diagnostic,omitempty"`
	Proof          *Certificate      `json:"proof,omitempty"`
	ProofFile      string            `json:"proof_file,omitempty"`
	Artifacts      map[string]string `json:"sha256,omitempty"`
}

func (r Report) failure(err error) Report {
	r.Verdict, r.Reason = verify.Unknown, err.Error()
	var diagnostic *types.Error
	switch {
	case errors.Is(err, ErrBound), errors.Is(err, context.DeadlineExceeded), errors.As(err, &diagnostic) && laws.IsFuelFailure(diagnostic):
		r.Verdict = verify.Bounded
	case errors.Is(err, ErrUnsupported):
		r.Verdict = verify.Unsupported
	}
	return r
}

// Run chooses the requested scope before executing any model. A failed proof
// may yield a finite counterexample, but never a finite success verdict.
func Run(ctx context.Context, req Request, search *engine.Search, replay []byte) (Report, error) {
	r := Report{Tool: req.Tool, Scope: Scope{Population: "unproved"}}
	if search != nil {
		r.Scope = Scope{Population: "fixed", Size: search.Size, Symmetry: search.Symmetry}
	}
	s, err := Load(req)
	if err != nil {
		failed := r.failure(err)
		if failed.Verdict == verify.Unknown {
			return r, err
		}
		return failed, nil
	}
	r.Model, r.Subject = &s.Model, s.Subject
	if search != nil {
		q := *search
		if replay != nil {
			q.Replay, err = replayActions(s, q.Size, replay)
			if err != nil {
				return r, err
			}
		}
		result, err := searchOnce(ctx, s, q, req)
		if err != nil {
			return r.failure(err), nil
		}
		r.Result = result
		return r, nil
	}
	if err := r.prove(ctx, s, req); err == nil {
		return r, nil
	} else {
		r = r.failure(err)
	}
	if r.Verdict != verify.Unknown {
		return r, nil
	}
	// Three positions expose the two endpoint roles plus a distinct actor.
	// This is a diagnostic probe, NOT a cutoff for reachable executions.
	const probeSize = 3
	probe, err := searchOnce(ctx, s, engine.Search{Size: probeSize, States: req.States, Depth: -1}, req)
	if err != nil {
		return r.failure(err), nil
	}
	if probe.Verdict == verify.Counterexample {
		r.Result = probe
		r.Reason = "reachable population violation: " + probe.Failed
		r.Scope = Scope{Population: "fixed", Size: probeSize}
	} else {
		r.DiagnosticSize, r.Diagnostic = probeSize, &probe
		if probe.Verdict == verify.Bounded {
			r.Verdict, r.Reason = verify.Bounded, probe.Reason
		}
	}
	return r, nil
}

func searchOnce(ctx context.Context, s *System, q engine.Search, req Request) (engine.Result, error) {
	d, err := execute(ctx, s, Operation{Search: &q}, req.Timeout)
	if err != nil {
		return engine.Result{}, err
	}
	return *d.Search, nil
}

// A replay may intentionally target a corrected implementation. Bind the
// requested population, size and alphabet, never import the old verdict.
func replayActions(s *System, size int, data []byte) (*[]engine.Action, error) {
	// Require an explicit actor even for index zero. Omitting it must
	// not silently change a witness into a replay on the first worker.
	var old struct {
		Report
		Trace *[]struct {
			Actor *int   `json:"actor"`
			Event string `json:"event"`
		} `json:"trace"`
	}
	if err := contract.DecodeStrict(data, &old); err != nil {
		return nil, fmt.Errorf("invalid population replay: %w", err)
	}
	if old.Verdict != verify.Counterexample || old.Scope.Population != "fixed" || old.Scope.Size != size || old.Model == nil || old.Model.Name != s.Name || !slices.Equal(old.Model.Events, s.Events) || old.Trace == nil {
		return nil, errors.New("expected a population counterexample for the same name, size and event alphabet")
	}
	trace := make([]engine.Action, len(*old.Trace))
	for i, a := range *old.Trace {
		if a.Actor == nil || *a.Actor < 0 || *a.Actor >= size || !slices.Contains(s.Events, a.Event) {
			return nil, fmt.Errorf("invalid population replay action %d", i+1)
		}
		trace[i] = engine.Action{Actor: *a.Actor, Event: a.Event}
	}
	return &trace, nil
}

func (r *Report) prove(ctx context.Context, s *System, req Request) error {
	certify := func() (Certificate, error) {
		source, branches, err := planRoles(s, r.Selected)
		if err != nil {
			return Certificate{}, err
		}
		cert, err := validate(s, r.Selected, source+"\n"+lifting)
		cert.Branches = branches
		return cert, err
	}
	cert, err := certify()
	if err != nil && (req.Automatic || len(req.Candidates) != 0) {
		candidates, poolErr := pool(s, req.Automatic)
		if poolErr != nil {
			return poolErr
		}
		r.Candidates = len(candidates)
		if len(candidates) != 0 {
			d, runErr := execute(ctx, s, Operation{Pool: candidates, Pairs: req.Pairs}, req.Timeout)
			if runErr != nil {
				return runErr
			}
			sel := d.Selection
			r.Selection = sel
			if sel.Bound != "" {
				return fmt.Errorf("%w: %s", ErrBound, sel.Bound)
			}
			if sel.Problem != "" {
				return fmt.Errorf("population induction: %s", sel.Problem)
			}
			for _, i := range sel.Kept {
				r.Selected = append(r.Selected, candidates[i])
			}
			if len(r.Selected) > 0 {
				cert, err = certify()
			}
		}
	}
	if err != nil {
		return err
	}
	if len(cert.Source) == 0 || cert.Checks < 2 {
		return errors.New("incomplete population proof")
	}
	r.Proof, r.ProofFile = &cert, s.ProofFile
	r.Artifacts = make(map[string]string, len(req.Files)+1)
	for file, data := range req.Files {
		r.Artifacts[file] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	r.Artifacts[s.ProofFile] = fmt.Sprintf("%x", sha256.Sum256(cert.Source))
	r.Verdict = verify.Proved
	r.Scope = Scope{Population: "all_finite", Minimum: 1, ExecutionLength: "unbounded"}
	return nil
}
