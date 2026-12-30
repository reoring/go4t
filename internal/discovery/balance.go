package discovery

import (
	"context"
	"encoding/binary"
	"slices"

	v "github.com/reoring/go4t/verify/discovery"
)

// balances minimizes event support independently in each connected group.
// A permit restricts replay and proof, not the projection of a constant step.
func balances(ctx context.Context, a *analysis, w *v.Work, exceptions bool) ([]v.Law, []hypothesis, error) {
	minTerms := 2
	if exceptions {
		minTerms = 1
	}
	if len(a.Deltas) < minTerms || w.Limits.Terms < minTerms {
		return nil, nil, ctx.Err()
	}

	var laws []v.Law
	var held []hypothesis
	var active []int
	flow := make([]int64, len(a.Deltas))
	for _, group := range a.Groups {
		active = active[:0]
		for _, field := range group {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			for _, d := range a.Deltas {
				if d[field] != 0 {
					active = append(active, field)
					break
				}
			}
		}
		if len(active) < minTerms {
			continue
		}

		// At the default bound, four fields cost at most 1,200 directions,
		// five already cost 8,403. Use signed subsets for wider groups.
		bound := w.Limits.Bound
		if len(active) > 4 {
			bound = min(bound, 1)
		}
		base, best := len(laws), len(a.Deltas)
		err := v.Directions(ctx, w, active, minTerms, bound, func(ts []v.Term) error {
			limit := best
			if len(ts) == 1 {
				limit = 1 // Single fields are only useful as competing exceptions.
			}
			projection := v.Law{Terms: ts}
			support, event := 0, -1
			for i, d := range a.Deltas {
				flow[i] = projection.Measure(d)
				if flow[i] != 0 {
					support++
					if support > limit {
						return nil
					}
					event = i
				}
			}
			balance := len(ts) > 1 && support > 0 && support < len(flow)
			exception := exceptions && support == 1
			if (!balance && !exception) || balanceDuplicate(ts, a.Deltas, flow) {
				return nil
			}
			l := observation(v.Balance, ts, a.Initial)
			l.Flow = slices.Clone(flow)
			if balance {
				if support < best {
					best = support
					clear(laws[base:])
					laws = laws[:base]
				}
				laws = append(laws, l)
			}
			if exception {
				held = append(held, hypothesis{Law: l, Event: event, Delta: flow[event]})
			}
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
		// Keep competing explanations for different events, even if one
		// uses more terms (e.g. Complete versus Retry). Do not prune the
		// separate leave-one-out hypotheses by this presentation preference.
		laws = laws[:base+balanceFront(laws[base:])]
	}
	return laws, held, ctx.Err()
}

// Directions enumerates by increasing width. Within one event support,
// retain ties and every improvement in coefficient complexity. These are
// search preferences, not a claim that discarded observations are equivalent.
func balanceFront(ls []v.Law) int {
	if len(ls) < 2 {
		return len(ls)
	}
	type minimum struct {
		width  int
		weight int64
	}
	best := make(map[string]minimum)
	var key []byte
	support := func(l v.Law) string {
		key = key[:0]
		for i, d := range l.Flow {
			if d != 0 {
				key = binary.AppendUvarint(key, uint64(i))
			}
		}
		return string(key)
	}
	// At most 64 terms of magnitude <= 2^20 from bounded enumeration.
	weight := func(l v.Law) (n int64) {
		for _, t := range l.Terms {
			n += max(t.Coefficient, -t.Coefficient)
		}
		return n
	}
	n := 0
	for lo := 0; lo < len(ls); {
		hi := lo + 1
		width := len(ls[lo].Terms)
		for hi < len(ls) && len(ls[hi].Terms) == width {
			hi++
		}
		for _, l := range ls[lo:hi] {
			k, c := support(l), weight(l)
			if prev, ok := best[k]; !ok || c < prev.weight {
				best[k] = minimum{width, c}
			}
		}
		for _, l := range ls[lo:hi] {
			if best[support(l)] == (minimum{width, weight(l)}) {
				ls[n] = l
				n++
			}
		}
		lo = hi
	}
	clear(ls[n:])
	return n
}

// An odd common factor cannot change support. A power of two can erase
// events on wrapping Int: check the smaller direction on those rows directly,
// never infer its flow by dividing an even observation.
func balanceDuplicate(ts []v.Term, deltas [][]int64, flow []int64) bool {
	var g int64
	for _, t := range ts {
		x := t.Coefficient
		if x < 0 {
			x = -x
		}
		for x != 0 {
			g, x = x, g%x
		}
		if g == 1 {
			return false
		}
	}
	if g&(g-1) != 0 {
		return true
	}
	for i, change := range flow {
		if change != 0 {
			continue
		}
		var half int64
		for _, t := range ts {
			half += (t.Coefficient / 2) * deltas[i][t.Field]
		}
		if half != 0 {
			return false
		}
	}
	return true
}
