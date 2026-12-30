package symbolic

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/reoring/go4t/verify"
	v "github.com/reoring/go4t/verify/symbolic"
)

// Simulation certifies a specific table, not the transfer that proposed it.
// Never return an unchecked table (or let later edits to discovery change it).
func simulate(ctx context.Context, m *Model, predicates []string, graph v.Graph, w *v.Work) Simulation {
	var tactics string
	if err := checkSimulation(ctx, m, predicates, graph, w, &tactics); err != nil {
		verdict := verify.Unknown
		if errors.Is(err, v.ErrLimit) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			verdict = verify.Bounded
		}
		return Simulation{Verdict: verdict, Reason: err.Error()}
	}
	graph.Blocks = slices.Clone(graph.Blocks)
	graph.Rows = slices.Clone(graph.Rows)
	for i, rows := range graph.Rows {
		graph.Rows[i] = slices.Clone(rows)
		for e, row := range rows {
			graph.Rows[i][e] = slices.Clone(row)
		}
	}
	return Simulation{Verdict: verify.Proved, Predicates: slices.Clone(predicates), Graph: &graph, Tactics: tactics}
}

func checkSimulation(ctx context.Context, m *Model, predicates []string, g v.Graph, w *v.Work, tactics *string) error {
	if err := simulationAttempt(ctx, len(predicates), w); err != nil {
		return err
	}
	if g.Width != len(predicates) || predicates[0] != "!"+m.Target+"(s)" {
		return errors.New("simulation projection does not match the target or graph width")
	}
	if err := simulationClosure(ctx, g, len(m.Events), w.Limits); err != nil {
		return err
	}
	b, err := newSimulationLaws(m, predicates)
	if err != nil {
		return err
	}
	for _, word := range g.Blocks {
		if err := b.block(word); err != nil {
			return err
		}
	}
	// Equality with !target is stronger than the required reflection.
	fmt.Fprintf(b, "law %sStart() { %sB%d(initial()) }\n", b.prefix, b.prefix, g.Blocks[0])
	fmt.Fprintf(b, "law %sReflect(%s State) { %sP0(%s) == !%s(%s) }\n", b.prefix, b.state, b.prefix, b.state, m.Target, b.state)
	for i, rows := range g.Rows {
		for e, row := range rows {
			if err := b.transition(ctx, m, g.Blocks[i], e, row, false); err != nil {
				return err
			}
		}
	}
	return b.check(ctx, m, tactics)
}

// One attempt is one fixed simulation or one grouped exclusion. Graph work
// was charged by Explore; on recheck enforce sizes without charging it again.
func simulationAttempt(ctx context.Context, width int, w *v.Work) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if width < 1 || width > 64 {
		return errors.New("invalid simulation width")
	}
	if width > w.Limits.Predicates {
		return cut("PREDICATE_LIMIT")
	}
	if w.Proofs >= w.Limits.Proofs {
		return cut("PROOF_LIMIT")
	}
	w.Proofs++
	return nil
}

// Traverse this table independently from its claimed initial word. Every
// listed block must be reached. An empty row still gets a coverage law: only
// absence of *allowed* transitions can justify it.
func simulationClosure(ctx context.Context, g v.Graph, events int, limits v.Limits) error {
	n := len(g.Blocks)
	if n == 0 || events == 0 || len(g.Rows) != n {
		return errors.New("incomplete simulation domain")
	}
	if n > limits.States || n > maxSimulationRows/events {
		return cut("SIMULATION_LIMIT")
	}
	index := make(map[uint64]int, n)
	for i, word := range g.Blocks {
		if _, dup := index[word]; dup || word>>g.Width != 0 || word&1 != 0 || len(g.Rows[i]) != events {
			return errors.New("invalid or unsafe simulation block")
		}
		index[word] = i
	}
	reached := make([]bool, n)
	reached[0] = true
	queue := []int{0}
	lastRow := make([]int, n)
	edges := 0
	for head := 0; head < len(queue); head++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		for event, row := range g.Rows[queue[head]] {
			if len(row) > limits.Edges-edges {
				return cut("ABSTRACT_EDGE_LIMIT")
			}
			edges += len(row)
			id := head*events + event + 1
			for _, dst := range row {
				i, ok := index[dst]
				if !ok || lastRow[i] == id {
					return errors.New("unknown or duplicate simulation successor")
				}
				lastRow[i] = id
				if !reached[i] {
					reached[i] = true
					queue = append(queue, i)
				}
			}
		}
	}
	if len(queue) != n {
		return errors.New("unreachable simulation block")
	}
	return nil
}
