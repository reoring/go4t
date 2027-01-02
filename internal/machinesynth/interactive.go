package machinesynth

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
)

// Interact asks only about complete implementations that survived the same
// search as Synthesize. A nil ask is a nonblocking request for the next question.
func Interact(ctx context.Context, source []byte, answers []Answer, ask func(Question) (string, error)) (*Interaction, error) {
	o, err := loadOracle(ctx, string(source))
	if err != nil {
		return nil, fmt.Errorf("history requirements: %w", err)
	}
	// The search cap is one million tables. Keep one ID per solution, not
	// one full copy of every table or an exponentially large question tree.
	var ids []uint32
	counts, err := enumerate(ctx, o, func(id int, _ []int) { ids = append(ids, uint32(id)) })
	if err != nil {
		return nil, err
	}
	r := &Interaction{Version: 1, Profile: "history-interactive", InputSHA256: fmt.Sprintf("%x", sha256.Sum256(source)), Search: counts, Decisions: []Decision{}}
	selected, err := o.resolve(ctx, ids, answers, ask, r)
	if err != nil {
		return nil, err
	}
	if r.Pending != nil {
		r.Outcome = "UNDERSPECIFIED"
		return r, nil
	}
	if len(r.Decisions) == 0 {
		r.Requirements = source
		r.Machine, err = emitChecked(ctx, o, selected, counts)
	} else {
		r.Requirements = refine(source, r.Decisions)
		// The portable requirements, not the in-memory decisions, must
		// independently select and certify exactly this complete table.
		r.Machine, err = Synthesize(ctx, string(r.Requirements))
		if err == nil {
			ir := r.Machine.IR
			if ir.Machine.Initial != o.States[selected.Initial] || len(ir.Rows) != len(selected.Next) {
				return nil, fmt.Errorf("refined machine changed initial state or table size")
			}
			for i, n := range selected.Next {
				if ir.Rows[i] != [3]string{o.States[i/len(o.Events)], o.Events[i%len(o.Events)], o.States[n]} {
					return nil, fmt.Errorf("refined machine differs at row %d", i)
				}
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.RequirementsSHA256 = fmt.Sprintf("%x", sha256.Sum256(r.Requirements))
	r.History = &r.Machine.History
	r.Outcome = "SYNTHESIZED"
	return r, nil
}

func refine(source []byte, decisions []Decision) []byte {
	out := slices.Clone(source)
	if out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	for _, d := range decisions {
		out = fmt.Appendf(out, "//go4t:transition %s %s %s\n", d.Question.State, d.Question.Event, d.Next)
	}
	return out
}

func (o *oracle) resolve(ctx context.Context, ids []uint32, answers []Answer, ask func(Question) (string, error), r *Interaction) (implementation, error) {
	base := len(o.States)
	for len(ids) > 1 {
		q, stride, err := o.question(ctx, ids)
		if err != nil {
			return implementation{}, err
		}
		var next string
		switch {
		case len(answers) > 0:
			a := answers[0]
			answers = answers[1:]
			if a.State != q.State || a.Event != q.Event {
				return implementation{}, fmt.Errorf("INVALID: answer %d is for (%s, %s), expected (%s, %s)", len(r.Decisions)+1, a.State, a.Event, q.State, q.Event)
			}
			next = a.Next
		case ask != nil:
			next, err = ask(q)
			if err != nil {
				return implementation{}, err
			}
		default:
			r.Pending = &q
			return implementation{}, nil
		}
		if err := ctx.Err(); err != nil {
			return implementation{}, err
		}
		v := slices.Index(o.States, next)
		kept := ids[:0]
		for _, id := range ids {
			if int(id)/stride%base == v {
				kept = append(kept, id)
			}
		}
		if len(kept) == 0 {
			return implementation{}, fmt.Errorf("INVALID: step(%s, %s) cannot return %q", q.State, q.Event, next)
		}
		ids = kept
		r.Decisions = append(r.Decisions, Decision{Question: q, Next: next, Remaining: len(ids)})
	}
	if len(answers) != 0 {
		return implementation{}, fmt.Errorf("INVALID: surplus answer %d", len(r.Decisions)+1)
	}
	return o.decodeTable(int(ids[0])), ctx.Err()
}

func (o *oracle) decodeTable(id int) implementation {
	base := len(o.States)
	selected := implementation{Initial: o.Initial, Next: make([]int, base*len(o.Events))}
	for i := range selected.Next {
		selected.Next[i] = id % base
		id /= base
	}
	return selected
}

// Minimize the worst remaining bucket, with stable state-major ties.
// The digit at stride S^row is exactly the destination of that row.
func (d domains) question(ctx context.Context, ids []uint32) (Question, int, error) {
	base, width := len(d.States), len(d.Events)
	counts := make([]int, base)
	best := Question{Candidates: len(ids)}
	bestStride, worst, stride := 0, len(ids), 1
	for row := range base * width {
		if err := ctx.Err(); err != nil {
			return Question{}, 0, err
		}
		clear(counts)
		largest := 0
		for _, id := range ids {
			n := int(id) / stride % base
			counts[n]++
			largest = max(largest, counts[n])
			if largest >= worst {
				break
			}
		}
		if largest < worst {
			worst, bestStride = largest, stride
			best.State, best.Event = d.States[row/width], d.Events[row%width]
			best.Options = best.Options[:0]
			for i, n := range counts {
				if n != 0 {
					best.Options = append(best.Options, Option{Next: d.States[i], Remaining: n})
				}
			}
			if worst == (len(ids)+base-1)/base {
				break
			}
		}
		stride *= base
	}
	return best, bestStride, ctx.Err()
}
