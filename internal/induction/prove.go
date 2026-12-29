package induction

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"

	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
	engine "github.com/reoring/go4t/verify/induction"
)

type Request struct {
	Files       map[string][]byte
	Tool        string
	Target      string
	Composition string
	Candidates  []string
	Automatic   bool
	Limits      Limits
}

// Prove first tries P alone. A diagnostic driver is needed only when the
// checker cannot close that proof. Selection cannot issue a proof verdict.
func Prove(ctx context.Context, req Request) (Report, error) {
	r := Report{Target: req.Target, Tool: req.Tool, Requested: req.Candidates, Automatic: req.Automatic, Limits: req.Limits,
		Proof: Proof{Base: "NOT_RUN", Preservation: "NOT_RUN", Consequence: "NOT_RUN"}}
	if req.Limits.Pairs == 0 || req.Limits.Pairs > engine.MaxPairs || req.Limits.States <= 0 || req.Limits.Timeout <= 0 {
		return r, errors.New("invalid induction limits")
	}
	s, err := Load(req.Files, req.Target, req.Candidates, req.Tool)
	if err != nil {
		var diagnostic *types.Error
		switch {
		case errors.As(err, &diagnostic) && laws.IsFuelFailure(diagnostic):
			return r.failed(verify.Bounded, err.Error()), nil
		case errors.Is(err, ErrUnsupported):
			return r.failed(verify.Unsupported, err.Error()), nil
		default:
			return r, err
		}
	}
	r.Subject, r.Alphabet = s.Subject, s.Events
	if req.Composition != "" {
		return proveComposition(ctx, req, s, r)
	}
	certify := func(selected []engine.Candidate, ids []string) bool {
		region := regionID(s.Subject, ids)
		r.Proof = Certify(s, selected, region)
		if r.Proof.Subject != s.Subject || r.Proof.Region != region {
			r = r.failed(verify.Unknown, "certificate identity mismatch")
			return true
		}
		if !r.Proof.Complete() {
			return false
		}
		r.certified(req.Files, s.ProofFile)
		return true
	}
	if certify(nil, nil) {
		return r, nil
	}
	r.Candidates, err = engine.Pool(req.Candidates, s.Fields, req.Automatic)
	if err != nil {
		return r.failed(verify.Bounded, err.Error()), nil
	}
	obs, err := Observe(ctx, s, r.Candidates, req.Limits)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return r.failed(verify.Bounded, "diagnostic execution timeout"), nil
		}
		return r.failed(verify.Unknown, err.Error()), nil
	}
	r.Observation = &obs
	if obs.Problem != "" {
		return r.failed(verify.Unknown, obs.Problem), nil
	}
	if obs.Bound != "" {
		return r.failed(verify.Bounded, obs.Bound), nil
	}
	if obs.Witness != nil || obs.Initial != nil {
		return r.diagnose(), nil
	}
	if obs.Reachability != nil {
		return r.failed(verify.Unknown, "unexpected reachability report without induction witness"), nil
	}
	if len(obs.Kept) > 0 {
		selected := make([]engine.Candidate, 0, len(obs.Kept))
		for _, c := range r.Candidates {
			if len(selected) < len(obs.Kept) && c.ID == obs.Kept[len(selected)] {
				selected = append(selected, c)
			}
		}
		if len(selected) != len(obs.Kept) {
			return r.failed(verify.Unknown, "selection does not identify an ordered subset of candidates"), nil
		}
		direct := r.Proof
		r.Direct = &direct
		if certify(selected, obs.Kept) {
			return r, nil
		}
	}
	if r.Proof.Base == "BOUNDED" || r.Proof.Preservation == "BOUNDED" || r.Proof.Consequence == "BOUNDED" {
		return r.failed(verify.Bounded, r.Proof.Reason), nil
	}
	return r.failed(verify.Unknown, r.Proof.Reason), nil
}

func (r *Report) certified(files map[string][]byte, proofFile string) {
	r.Verdict, r.ExecutionLength = verify.Proved, "unbounded"
	r.Artifacts = make(map[string]string, len(files)+1)
	for name, data := range files {
		r.Artifacts[name] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	r.Artifacts[proofFile] = fmt.Sprintf("%x", sha256.Sum256(r.Proof.Source))
	r.ProofFile = proofFile
}

func (r Report) failed(verdict verify.Verdict, reason string) Report {
	r.Verdict, r.Reason, r.Proof.Source = verdict, reason, nil
	return r
}

// A step witness is not a path. Only a separate BFS from initial(),
// followed by successful reproduction of its first violation, supplies one.
func (r Report) diagnose() Report {
	if r.Initial != nil && r.Proof.Base == "PROVED" || r.Witness != nil && r.Proof.Preservation == "PROVED" {
		return r.failed(verify.Unknown, "execution contradicts checked induction evidence")
	}
	reach := r.Reachability
	if reach == nil {
		return r.failed(verify.Unknown, "missing reachability evidence")
	}
	switch reach.Verdict {
	case verify.Counterexample:
		if (len(reach.Events) == 0) != (r.Initial != nil) {
			return r.failed(verify.Unknown, "inconsistent initial-state evidence")
		}
		for _, event := range reach.Events {
			if !slices.Contains(r.Alphabet, event) {
				return r.failed(verify.Unknown, "trace contains an unknown event")
			}
		}
		path := append([]string{}, reach.Events...)
		r.Events = &path
		return r.failed(verify.Counterexample, "reachable safety violation")
	case verify.Exhaustive:
		if r.Initial != nil || r.Witness == nil || r.Witness.Failed != r.Target {
			return r.failed(verify.Unknown, "inconsistent induction witness")
		}
		return r.failed(verify.Unknown, "NOT_INDUCTIVE")
	case verify.Bounded:
		return r.failed(verify.Bounded, reach.Reason)
	default:
		return r.failed(verify.Unknown, "unconfirmed reachability: "+reach.Reason)
	}
}
