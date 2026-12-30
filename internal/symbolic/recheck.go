package symbolic

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/reoring/go4t/verify"
)

// Recheck accepts only the selected model and the already emitted proof.
// Discovery metadata is not authenticated by a theorem, so never echo it
// as a newly verified result. The optional relation is checked independently.
func Recheck(ctx context.Context, req Request, saved Report, proof []byte) (Report, error) {
	r := newReport(req)
	r.Discovery.Backend = "none"
	if err := validateLimits(req.Limits); err != nil {
		return r, err
	}
	ctx, cancel := context.WithTimeout(ctx, req.Limits.Timeout)
	defer cancel()
	m, err := load(ctx, req)
	if err != nil {
		return r, err
	}
	r.Subject, r.Alphabet = m.Subject, m.Events
	if saved.Version != r.Version || saved.ProofRoute != r.ProofRoute || saved.Proof.Backend != "native" || saved.Proof.SMTUsed ||
		saved.Subject != r.Subject || saved.Target != r.Target || saved.Allowed != r.Allowed ||
		!slices.Equal(m.Events, saved.Alphabet) || m.ProofFile != saved.ProofFile || saved.Tool != r.Tool || saved.Verdict != verify.Proved ||
		saved.ExecutionLength != "unbounded" || saved.Events != nil || saved.Reason != "" || !maps.Equal(saved.Artifacts, digests(req.Files, m.ProofFile, proof)) {
		return r, errors.New("symbolic proof does not match original model, target, tool or artifact digests")
	}
	r.Proof = recheckProof(ctx, m, saved.Proof.Region, proof)
	r.Proof.Backend = "native"
	if !r.Proof.Complete() || r.Proof.Region != saved.Proof.Region || r.Proof.Base != saved.Proof.Base || r.Proof.Preservation != saved.Proof.Preservation || r.Proof.Consequence != saved.Proof.Consequence || r.Proof.Branches != saved.Proof.Branches || saved.Proof.Reason != "" {
		return r, errors.New("symbolic certificate failed independent verification: " + r.Proof.Reason)
	}
	sim := saved.Simulation
	if sim.Verdict != "" || sim.Graph != nil || sim.Predicates != nil || sim.Reason != "" || sim.Tactics != "" || req.RequireSimulation {
		if sim.Verdict != verify.Proved || sim.Graph == nil || sim.Reason != "" || sim.Tactics == "" {
			return r, errors.New("missing checked simulation")
		}
		if err := checkSimulation(ctx, m, sim.Predicates, *sim.Graph, &r.Discovery.Work, &sim.Tactics); err != nil {
			return r, err
		}
		r.Simulation = sim
	}
	if err := ctx.Err(); err != nil {
		return r, err
	}
	r.Verdict, r.ExecutionLength, r.ProofFile, r.Artifacts = verify.Proved, "unbounded", m.ProofFile, saved.Artifacts
	return r, nil
}
