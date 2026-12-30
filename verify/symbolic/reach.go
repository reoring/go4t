package symbolic

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

func searchMask(ctx context.Context, start uint64, width int, post Post, w *Work) (uint64, error) {
	if ctx == nil || post == nil || w == nil || w.States < 0 || w.Edges < 0 {
		return 0, errors.New("invalid symbolic search inputs")
	}
	if width < 1 || width > 64 || start>>width != 0 {
		return 0, errors.New("invalid symbolic width or initial block")
	}
	return uint64(1)<<width - 1, ctx.Err()
}

func (w *Work) chargeState() error {
	if w.States >= w.Limits.States {
		return fmt.Errorf("%w: ABSTRACT_STATE_LIMIT", ErrLimit)
	}
	w.States++
	return nil
}

type predecessor struct {
	from  uint64
	event int
}

// Explore visits blocks in FIFO order, breaking ties by event and then by
// successor word. Only a nil trace with no error denotes a closed graph.
func Explore(ctx context.Context, start uint64, width, events int, post Post, w *Work) (Search, error) {
	mask, err := searchMask(ctx, start, width, post, w)
	if err != nil {
		return Search{}, err
	}
	if events < 1 {
		return Search{}, errors.New("empty symbolic event alphabet")
	}
	if err := w.chargeState(); err != nil {
		return Search{}, err
	}
	g := Graph{Width: width, Blocks: []uint64{start}, Rows: [][][]uint64{nil}}
	if start&1 != 0 {
		return Search{Graph: g, Trace: &Trace{Blocks: []uint64{start}, Events: []int{}}}, nil
	}
	prev := map[uint64]predecessor{start: {}}
	var words postWords
	for i := 0; i < len(g.Blocks); i++ {
		from := g.Blocks[i]
		for event := range events {
			if err := words.load(ctx, post, from, event, mask, Cube{}); err != nil {
				return Search{}, err
			}
			g.Rows[i] = append(g.Rows[i], nil)
			for len(words) > 0 {
				to, err := words.take(ctx, w)
				if err != nil {
					return Search{}, err
				}
				g.Rows[i][event] = append(g.Rows[i][event], to)
				if _, seen := prev[to]; seen {
					continue
				}
				if err := w.chargeState(); err != nil {
					return Search{}, err
				}
				prev[to] = predecessor{from, event}
				g.Blocks = append(g.Blocks, to)
				g.Rows = append(g.Rows, nil)
				if to&1 != 0 {
					return badTrace(ctx, g, prev, to)
				}
			}
		}
	}
	return Search{Graph: g}, nil
}

func badTrace(ctx context.Context, g Graph, prev map[uint64]predecessor, at uint64) (Search, error) {
	path := &Trace{Blocks: []uint64{at}}
	for at != g.Blocks[0] {
		if err := ctx.Err(); err != nil {
			return Search{}, err
		}
		p := prev[at]
		path.Events = append(path.Events, p.event)
		path.Blocks = append(path.Blocks, p.from)
		at = p.from
	}
	slices.Reverse(path.Events)
	slices.Reverse(path.Blocks)
	return Search{Graph: g, Trace: path}, nil
}
