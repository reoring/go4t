package population

import (
	"encoding/binary"
	"fmt"
	"slices"

	"github.com/reoring/go4t/verify"
)

// Explore checks one fixed population. Search counts distinct states (or
// orbits); replay counts distinct labeled states along just the supplied path.
// As in explore.Search, zero states means unlimited and depth -1 has no cut.
func Explore(m Model, q Search) Result {
	if q.Size < 1 || q.Size > MaxSize {
		return Result{Verdict: verify.Unsupported, Reason: fmt.Sprintf("population size must be between 1 and %d", MaxSize)}
	}
	if q.States < 0 || q.Depth < -1 {
		return Result{Verdict: verify.Unsupported, Reason: "invalid population search limits"}
	}
	if m.Step == nil || len(m.Events) == 0 || !m.validOrdinals(m.InitialShared, m.InitialWorker) {
		return Result{Verdict: verify.Unsupported, Reason: "incomplete population model"}
	}
	events := make(map[string]int, len(m.Events))
	for i, name := range m.Events {
		if name == "" {
			return Result{Verdict: verify.Unsupported, Reason: "empty event name"}
		}
		if _, ok := events[name]; ok {
			return Result{Verdict: verify.Unsupported, Reason: fmt.Sprintf("ambiguous event %q", name)}
		}
		events[name] = i
	}
	if q.Replay != nil {
		// Resolve even the suffix after a possible violation before calling
		// the model. Neither the size nor an actor ID comes from an orbit.
		for _, a := range *q.Replay {
			if a.Actor < 0 || a.Actor >= q.Size {
				return Result{Verdict: verify.Unsupported, Reason: fmt.Sprintf("actor %d out of range for size %d", a.Actor, q.Size)}
			}
			if _, ok := events[a.Event]; !ok {
				return Result{Verdict: verify.Unsupported, Reason: fmt.Sprintf("unknown event %q", a.Event)}
			}
		}
		r, _ := replay(m, q.Size, events, *q.Replay)
		return r
	}

	walk, initial := newWalk(m, q)
	mismatch := Result{Verdict: verify.Unknown, Reason: "population violation did not reproduce at the same prefix"}
	if failed := m.stateFailure(walk.g, walk.workers); failed != "" {
		r, _ := replay(m, q.Size, events, nil)
		if r.Failed != failed {
			return mismatch
		}
		return r
	}

	// Lift online: only the visited key is sorted. Each FIFO entry retains
	// the concrete representative reached by its parent and action. This
	// also preserves labeled BFS tie-breaking (actor, then event order).
	type node struct {
		state  string
		parent int
		action Action
	}
	queue := []node{{state: initial}}
	var tried map[int]struct{}
	if q.Symmetry {
		tried = make(map[int]struct{})
	}
	for head, depth := 0, 0; head < len(queue); depth++ {
		if depth == q.Depth {
			return Result{Verdict: verify.Bounded, Reason: "depth limit", Checked: uint64(len(queue))}
		}
		for end := len(queue); head < end; head++ {
			walk.load(queue[head].state)
			queue[head].state = "" // only predecessors are needed from now on
			g := walk.g
			clear(tried)
			for actor, a := range walk.workers {
				if q.Symmetry {
					if _, ok := tried[a]; ok {
						continue // one concrete actor per distinct local value
					}
					tried[a] = struct{}{}
				}
				for event, name := range m.Events {
					key, r := walk.advance(actor, event)
					if r.Verdict == verify.Counterexample {
						path := make([]Action, depth+1)
						path[depth] = Action{actor, name}
						for at, i := head, depth; i > 0; i-- {
							path[i-1] = queue[at].action
							at = queue[at].parent
						}
						got, last := replay(m, q.Size, events, path)
						if got.Failed != r.Failed || len(*got.Trace) != len(path) || last != walk.endpoint(g, a) {
							return mismatch
						}
						r.Trace = &path
						return r
					}
					if r.Verdict != "" {
						return r
					}
					if key != "" {
						queue = append(queue, node{key, head, Action{actor, name}})
					}
					walk.g, walk.workers[actor] = g, a
				}
			}
		}
	}
	return Result{Verdict: verify.Exhaustive, Checked: uint64(len(queue))}
}

func (m Model) validOrdinals(g, a int) bool {
	return g >= 0 && g < m.SharedCount && a >= 0 && a < m.WorkerCount
}

func (m Model) stateFailure(g int, workers []int) string {
	if m.Global != nil && !m.Global(g) {
		return "global"
	}
	if m.Local != nil {
		for _, a := range workers {
			if !m.Local(g, a) {
				return "local"
			}
		}
	}
	if m.Pair != nil {
		// Within a run of equal workers, its first two positions cover
		// the equal-value pair. Never assume the relation is symmetric.
		for i, a := range workers {
			if i > 0 && workers[i-1] == a {
				continue
			}
			for j := i + 1; j < len(workers); j++ {
				b := workers[j]
				if j > i+1 && workers[j-1] == b {
					continue
				}
				if !m.Pair(g, a, b) || !m.Pair(g, b, a) {
					return "pair"
				}
			}
		}
	}
	return ""
}

// A walk owns one mutable labeled state. Keys contain the shared ordinal
// followed by all worker ordinals. Varints keep small domains compact without
// truncating large values or allocating a table indexed by the domain size.
type walk struct {
	model   Model
	g       int
	workers []int
	sorted  []int
	buf     []byte
	seen    map[string]struct{}
	limit   int
}

func newWalk(m Model, q Search) (*walk, string) {
	w := &walk{model: m, g: m.InitialShared, workers: make([]int, q.Size), limit: q.States}
	for i := range w.workers {
		w.workers[i] = m.InitialWorker
	}
	if q.Symmetry {
		w.sorted = make([]int, q.Size)
	}
	initial := string(w.key(w.workers))
	w.seen = map[string]struct{}{initial: {}}
	return w, initial
}

func (w *walk) key(workers []int) []byte {
	w.buf = binary.AppendUvarint(w.buf[:0], uint64(w.g))
	for _, a := range workers {
		w.buf = binary.AppendUvarint(w.buf, uint64(a))
	}
	return w.buf
}

func (w *walk) load(key string) {
	buf := []byte(key)
	g, n := binary.Uvarint(buf)
	w.g = int(g)
	buf = buf[n:]
	for i := range w.workers {
		a, n := binary.Uvarint(buf)
		w.workers[i] = int(a)
		buf = buf[n:]
	}
}

// advance returns a concrete key only for a newly discovered state. A
// returning edge, including a self-loop, still has its own pre-state effect.
func (w *walk) advance(actor, event int) (string, Result) {
	m := &w.model
	g, a := w.g, w.workers[actor]
	w.g, w.workers[actor] = m.Step(g, a, event)
	if !m.validOrdinals(w.g, w.workers[actor]) {
		return "", Result{Verdict: verify.Unknown, Reason: "population step returned an invalid ordinal", Checked: uint64(len(w.seen))}
	}
	var key, failed string
	if w.g != g || w.workers[actor] != a {
		values := w.workers
		if w.sorted != nil {
			copy(w.sorted, values)
			slices.Sort(w.sorted)
			values = w.sorted
		}
		buf := w.key(values)
		if _, known := w.seen[string(buf)]; !known {
			if len(w.seen) == w.limit {
				return "", Result{Verdict: verify.Bounded, Reason: "state limit", Checked: uint64(len(w.seen))}
			}
			key = string(buf)
			w.seen[key] = struct{}{}
			failed = m.stateFailure(w.g, values)
			if w.sorted != nil {
				key = string(w.key(w.workers))
			}
		}
	}
	if failed == "" && m.Effect != nil && !m.Effect(g, a, event) {
		failed = "effect"
	}
	if failed != "" {
		return "", Result{Verdict: verify.Counterexample, Failed: failed, Checked: uint64(len(w.seen))}
	}
	return key, Result{}
}

// The post-state and the two overwritten values identify both ends of the
// last transition, even if a non-pure model fails twice for different states.
type endpoint struct {
	g, a  int
	after string
}

func (w *walk) endpoint(g, a int) endpoint {
	return endpoint{g, a, string(w.key(w.workers))}
}

func replay(m Model, size int, events map[string]int, path []Action) (Result, endpoint) {
	w, _ := newWalk(m, Search{Size: size})
	if failed := m.stateFailure(w.g, w.workers); failed != "" {
		return Result{Verdict: verify.Counterexample, Failed: failed, Checked: 1, Trace: &[]Action{}}, endpoint{}
	}
	for i, action := range path {
		g, a := w.g, w.workers[action.Actor]
		_, r := w.advance(action.Actor, events[action.Event])
		if r.Verdict == verify.Counterexample {
			prefix := path[: i+1 : i+1]
			r.Trace = &prefix
			return r, w.endpoint(g, a)
		}
		if r.Verdict != "" {
			return r, endpoint{}
		}
	}
	return Result{Verdict: verify.Tested, Checked: uint64(len(w.seen))}, endpoint{}
}
