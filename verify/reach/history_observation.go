package reach

import (
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/observation"
)

// HistoryObservationLimit independently bounds expanded pair evidence (event
// names, retaining at least the first pair), candidate fact rows times width,
// and separation work. These optional limits never turn a breach into a pass.
const HistoryObservationLimit = 100000

// Compare product representatives, not raw words or just the shortest
// violation. Index the clean side by State and walk both sides in BFS order.
func (x *historySearch[S, H]) contrasts(costs map[string]uint64) {
	r := &x.report
	clean := make(map[S][]int)
	for i := range x.rows {
		p := x.rows[i].product
		if !p.unknown && !p.breach {
			clean[p.state] = append(clean[p.state], i)
		}
	}
	remaining := HistoryObservationLimit
	for i := range x.rows {
		right := &x.rows[i]
		if !right.product.breach || right.product.unknown {
			continue
		}
		for _, j := range clean[right.product.state] {
			left := &x.rows[j]
			remaining -= left.depth + right.depth
			if remaining < 0 && len(r.Pairs) != 0 {
				r.PairsBounded = true
				return
			}
			if x.ctx.Err() != nil || !x.replayRow(j) || !x.replayRow(i) {
				return
			}
			r.Pairs = append(r.Pairs, HistoryPair{Left: left.path, Right: right.path})
		}
	}
	if len(costs) == 0 || len(r.Pairs) == 0 || r.Traversal != verify.Exhaustive || r.UnknownStates != 0 {
		return
	}
	if len(r.Pairs) > HistoryObservationLimit/len(costs) {
		r.Refinement = &observation.Result{Bounded: true}
		return
	}
	pairs := make([]observation.Pair, 0, len(r.Pairs))
	for i := range x.rows {
		right := &x.rows[i]
		if !right.product.breach || right.path == nil {
			continue
		}
		for _, j := range clean[right.product.state] {
			if x.ctx.Err() != nil {
				return
			}
			pairs = append(pairs, observation.Pair{Left: x.values(&x.rows[j]), Right: x.values(right)})
		}
	}
	result, err := observation.Separate(pairs, costs, HistoryObservationLimit)
	if err != nil {
		r.RefinementError = err.Error()
		return
	}
	r.Refinement = &result
}

// A product can occur in many pairs. Reconstruct and replay its prefix once
// from reset, before using that row for either evidence or field selection.
func (x *historySearch[S, H]) replayRow(i int) bool {
	row := &x.rows[i]
	if row.path == nil {
		path := x.path(i, "")
		if !x.confirm(path, row.product) {
			return false
		}
		row.path = path
	}
	return true
}

func (x *historySearch[S, H]) values(row *historyRow[S, H]) map[string]bool {
	if row.facts == nil {
		row.facts = make(map[string]bool, len(x.monitor.Facts))
		for _, f := range x.monitor.Facts {
			row.facts[f.Name] = f.Value(row.product.memory, row.product.state)
		}
	}
	return row.facts
}
