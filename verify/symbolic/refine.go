package symbolic

import (
	"context"
	"errors"
)

// Survives reports whether a path from start has exactly the old event and
// block sequences after projecting away the appended high bits. Equal widths
// also support tightening a relation without changing the predicates.
func Survives(ctx context.Context, old Trace, oldWidth, newWidth int, start uint64, post Post, w *Work) (bool, error) {
	mask, err := searchMask(ctx, start, newWidth, post, w)
	if err != nil {
		return false, err
	}
	if oldWidth < 1 || oldWidth > newWidth || len(old.Blocks)-1 != len(old.Events) {
		return false, errors.New("invalid symbolic trace dimensions")
	}
	low := uint64(1)<<oldWidth - 1
	for i, block := range old.Blocks {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if block&^low != 0 || i > 0 && old.Events[i-1] < 0 {
			return false, errors.New("invalid symbolic trace block or event")
		}
	}
	if err := w.chargeState(); err != nil {
		return false, err
	}
	if start&low != old.Blocks[0] {
		return false, nil
	}

	// Merge lifts only at the same position. A later occurrence of the
	// same word can have an entirely different required suffix.
	frontier := []uint64{start}
	var next []uint64
	seen := make(map[uint64]bool)
	var words postWords
	for i, event := range old.Events {
		match := Cube{Known: low, Value: old.Blocks[i+1]}
		clear(seen)
		next = next[:0]
		for _, from := range frontier {
			if err := words.load(ctx, post, from, event, mask, match); err != nil {
				return false, err
			}
			for len(words) > 0 {
				to, err := words.take(ctx, w)
				if err != nil {
					return false, err
				}
				if seen[to] {
					continue
				}
				if err := w.chargeState(); err != nil {
					return false, err
				}
				if i+1 == len(old.Events) {
					return true, nil
				}
				seen[to] = true
				next = append(next, to)
			}
		}
		if len(next) == 0 {
			return false, nil
		}
		frontier, next = next, frontier
	}
	return true, nil
}
