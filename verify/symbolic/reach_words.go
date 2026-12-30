package symbolic

import (
	"container/heap"
	"context"
	"errors"
	"fmt"
)

// Merge one ascending stream per compatible cube. Space depends on the
// compressed post, even when one cube denotes all 2^64 words.
type wordStream struct{ word, free uint64 }
type postWords []wordStream

func (h postWords) Len() int           { return len(h) }
func (h postWords) Less(i, j int) bool { return h[i].word < h[j].word }
func (h postWords) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *postWords) Push(x any)        { *h = append(*h, x.(wordStream)) }
func (h *postWords) Pop() any {
	last := len(*h) - 1
	x := (*h)[last]
	*h = (*h)[:last]
	return x
}

// Intersect with the required old block before expanding any free bits.
func (h *postWords) load(ctx context.Context, post Post, from uint64, event int, mask uint64, match Cube) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cubes, err := post(ctx, from, event)
	if err != nil {
		return err
	}
	*h = (*h)[:0]
	for _, c := range cubes {
		if err := ctx.Err(); err != nil {
			return err
		}
		if c.Known&^mask != 0 || c.Value&^c.Known != 0 {
			return errors.New("invalid symbolic successor cube")
		}
		if (c.Value^match.Value)&c.Known&match.Known != 0 {
			continue
		}
		*h = append(*h, wordStream{c.Value | match.Value, mask &^ (c.Known | match.Known)})
	}
	heap.Init(h)
	return ctx.Err()
}

// Charge once per distinct (source, event, destination), even for overlapping
// cubes. Subtracting the free mask counts up on just those bit positions.
func (h *postWords) take(ctx context.Context, w *Work) (uint64, error) {
	if w.Edges >= w.Limits.Edges {
		return 0, fmt.Errorf("%w: ABSTRACT_EDGE_LIMIT", ErrLimit)
	}
	word := (*h)[0].word
	for len(*h) > 0 && (*h)[0].word == word {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		free := (*h)[0].free
		sub := word & free
		if sub == free {
			heap.Pop(h)
		} else {
			(*h)[0].word = word&^free | (sub-free)&free
			heap.Fix(h, 0)
		}
	}
	w.Edges++
	return word, nil
}
