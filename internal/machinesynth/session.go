package machinesynth

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
)

// Session compares successive trusted inputs in process. Its zero value starts
// cold. Use sequentially; no candidate classifications enter from outside.
type Session struct {
	index  *searchIndex
	digest string
}

// Update installs only a complete revision. A conflict or an open question is
// a completed classification, but never supplies an implementation.
func (s *Session) Update(ctx context.Context, source []byte) (*Revision, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	o, err := loadOracle(ctx, string(source))
	if err != nil {
		return nil, fmt.Errorf("history requirements: %w", err)
	}
	index, counts, ids, work, err := scanRevision(ctx, s.index, o)
	if err != nil {
		return nil, err
	}
	r := &Revision{Version: 1, Profile: "history-incremental", InputSHA256: fmt.Sprintf("%x", sha256.Sum256(source)), PreviousSHA256: s.digest, Search: counts, Reuse: work}
	switch len(ids) {
	case 0:
		r.Outcome = "CONFLICT"
	case 1:
		// Even a complete cache hit needs new proofs, Go observations and
		// history replay against the current model and explicit constraints.
		selected := o.decodeTable(int(ids[0]))
		r.Machine, err = emitChecked(ctx, o, selected, counts)
		if err != nil {
			return nil, err
		}
		// The caller owns its result. Never expose the index's domain slices.
		r.Machine.IR.Types.State = slices.Clone(o.States)
		r.Machine.IR.Types.Event = slices.Clone(o.Events)
		r.History = &r.Machine.History
		r.Outcome = "SYNTHESIZED"
	default:
		q, _, err := o.question(ctx, ids)
		if err != nil {
			return nil, err
		}
		r.Question = &q
		r.Outcome = "UNDERSPECIFIED"
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.index, s.digest = index, r.InputSHA256
	return r, nil
}

// requireUnique is the strict gate for model comparisons. A question must
// never become a default selection on behalf of diff or controller.
func (s *Session) requireUnique(ctx context.Context, source []byte) (*Result, error) {
	r, err := s.Update(ctx, source)
	if err != nil {
		return nil, err
	}
	if r.Machine != nil {
		return r.Machine, nil
	}
	if q := r.Question; q != nil {
		return nil, fmt.Errorf("UNDERSPECIFIED: (%s, %s) permits %s or %s", q.State, q.Event, q.Options[0].Next, q.Options[1].Next)
	}
	return nil, fmt.Errorf("CONFLICT: no %d-state machine satisfies the requirements", len(s.index.model.States))
}
