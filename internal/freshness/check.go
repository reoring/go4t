package freshness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/reoring/go4t/verify"
)

type Result struct {
	Obligation
	Law string `json:"law,omitempty"`
	verify.Report
}

// Replay retains the original bytes for exact World validation. Neither a
// verdict nor generated source from a saved report is evidence.
type Replay map[Obligation][]json.RawMessage

func DecodeReplay(data []byte) (Replay, error) {
	var saved struct {
		Obligations []struct {
			Obligation
			Inputs []json.RawMessage `json:"inputs"`
		} `json:"obligations"`
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		return nil, err
	}
	replay := make(Replay)
	for _, item := range saved.Obligations {
		if item.Inputs == nil {
			continue
		}
		if len(item.Inputs) != 2 || replay[item.Obligation] != nil {
			return nil, errors.New("expected one pair of Worlds per replayed obligation")
		}
		replay[item.Obligation] = item.Inputs
	}
	if len(replay) == 0 {
		return nil, errors.New("report contains no stability witness")
	}
	return replay, nil
}

// Check evaluates each signed obligation once across all paths and versions.
// Replays run only the supplied pairs, without proof search or enumeration.
func (p *Policy) Check(ctx context.Context, obligations []Obligation, replay Replay, timeout time.Duration) map[Obligation]Result {
	if len(obligations) == 0 {
		return nil
	}
	var proofs map[Obligation]*proof
	if replay == nil {
		proofs = p.prove(obligations)
	}
	w := witnesses{policy: p}
	defer w.close()
	results := make(map[Obligation]Result, len(obligations))
	for _, o := range obligations {
		if _, ok := results[o]; ok || replay != nil && replay[o] == nil {
			continue
		}
		r := Result{Obligation: o}
		if proof := proofs[o]; proof != nil {
			r.Law = proof.law
			if proof.err == nil {
				r.Verdict = verify.Proved
				results[o] = r
				continue
			}
		}
		report, err := w.run(ctx, o, replay[o], timeout)
		if err != nil {
			report = verify.Report{Verdict: verify.Unknown, Reason: err.Error()}
		}
		if proof := proofs[o]; proof != nil && report.Verdict != verify.Counterexample {
			report.Reason = fmt.Sprintf("%v; %s", proof.err, report.Reason)
		}
		r.Report = report
		results[o] = r
	}
	return results
}
