package contract

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/reoring/go4t/verify"
)

// ValidateSearch checks a source witness before model replay. The caller
// must also compare its identity to the selected model and contract.
func ValidateSearch(source ModelReport) error {
	c := source.Contract
	if source.Verdict != verify.Counterexample || c == nil || c.Trace == nil || c.Trace.Mode != "search" {
		return errors.New("expected an attributed search COUNTEREXAMPLE")
	}
	if c.Version != Version || c.Scope != "explore" || !identifier(c.Target) || strings.TrimSpace(c.Tool) == "" ||
		!ValidSHA256(c.SubjectSHA256) || !ValidSHA256(c.ContractSHA256) {
		return errors.New("invalid explore search identity")
	}
	t := c.Trace
	if t.Events == nil || !slices.Equal(t.Events, source.Events) {
		return errors.New("missing or inconsistent search trace events")
	}
	if len(t.Alphabet) == 0 {
		return errors.New("missing search event alphabet")
	}
	positions := make(map[string]uint64, len(t.Alphabet))
	for i, name := range t.Alphabet {
		if !identifier(name) || positions[name] != 0 {
			return fmt.Errorf("invalid or duplicate event %q in search alphabet", name)
		}
		positions[name] = uint64(i + 1)
	}
	// A shortest path has no repeated states. Its position in the full
	// breadth-first tree (excluding the root) bounds discoveries from above:
	// pruning repeated states can only move the witness earlier.
	var position uint64
	width := uint64(len(t.Alphabet))
	for _, name := range t.Events {
		index := positions[name]
		if index == 0 {
			return fmt.Errorf("unknown search event %q", name)
		}
		if position > (math.MaxUint64-index)/width {
			position = math.MaxUint64
		} else {
			position = position*width + index
		}
	}
	if source.Checked <= uint64(len(t.Events)) || source.Checked-1 > position {
		return errors.New("inconsistent search checked count")
	}
	if t.SHA256 != TraceDigest(c, t.Alphabet, t.Events) {
		return errors.New("invalid search trace digest")
	}
	return nil
}

// ValidatePair requires a separate replay of exactly the search witness.
// Evidence and gate results do not participate in model trace identity.
func ValidatePair(source, replay ModelReport) error {
	if err := ValidateSearch(source); err != nil {
		return err
	}
	s, r := source.Contract, replay.Contract
	if replay.Verdict != verify.Counterexample || r == nil || r.Trace == nil || r.Trace.Mode != "replay" {
		return errors.New("expected an attributed replay COUNTEREXAMPLE")
	}
	if r.Version != s.Version || r.Scope != s.Scope || r.Target != s.Target || r.Tool != s.Tool ||
		r.SubjectSHA256 != s.SubjectSHA256 || r.ContractSHA256 != s.ContractSHA256 {
		return errors.New("model replay identity differs from search")
	}
	a, b := s.Trace, r.Trace
	if b.Events == nil || !slices.Equal(b.Events, replay.Events) || !slices.Equal(a.Events, b.Events) ||
		!slices.Equal(a.Alphabet, b.Alphabet) || a.SHA256 != b.SHA256 {
		return errors.New("model replay trace differs from search")
	}
	// Replay visits only the shortest path, including the initial state.
	if replay.Checked != uint64(len(a.Events))+1 {
		return errors.New("inconsistent replay checked count")
	}
	return nil
}
