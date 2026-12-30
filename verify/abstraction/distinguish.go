package abstraction

import (
	"context"

	"github.com/reoring/go4t/verify"
)

// Distinguish reports a word separating two distinct quotient class IDs.
// Kind is the first difference along this word: state (possibly on the empty
// word), allowed, or output. The word need not be shortest.
func Distinguish(ctx context.Context, checked *CheckedModel, left, right int, l Limits) Contrast {
	if ctx == nil || checked == nil {
		return Contrast{Verdict: verify.Unsupported, Reason: "missing context or checked model"}
	}
	if l.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, l.Timeout)
		defer cancel()
	}
	g, tests := checked.artifact.Quotient, checked.artifact.Certificate.Tests
	n := len(g.Rows)
	if left < 0 || left >= n || right < 0 || right >= n || left == right {
		return Contrast{Verdict: verify.Unsupported, Reason: "expected two distinct quotient classes"}
	}
	values, err := certificateValues(ctx, g, tests, l)
	if err != nil {
		return Contrast{Verdict: failure(err), Reason: err.Error()}
	}
	for i := range tests {
		if err := ctx.Err(); err != nil {
			return Contrast{Verdict: failure(err), Reason: err.Error()}
		}
		if values.has(i*n+left) != values.has(i*n+right) {
			return certificateContrast(ctx, g, tests, i, left, right)
		}
	}
	return Contrast{Verdict: verify.Unsupported, Reason: "no separating predicate"}
}

// A guarded test may differ because the guard itself was refused. Replay
// actual rows in temporal order rather than reporting the predicate's leaf.
func certificateContrast(ctx context.Context, g Graph, tests []Predicate, i, left, right int) Contrast {
	word := []string{}
	for {
		if err := ctx.Err(); err != nil {
			return Contrast{Verdict: failure(err), Reason: err.Error()}
		}
		a, b := g.Rows[left], g.Rows[right]
		if !a.Label.Equal(b.Label) {
			return Contrast{Verdict: verify.Counterexample, Kind: "state", Events: word}
		}
		p := tests[i]
		if p.Kind == "state" {
			break
		}
		x, xok := a.Edge(p.Event)
		y, yok := b.Edge(p.Event)
		word = append(word, g.Events[p.Event])
		if xok != yok {
			return Contrast{Verdict: verify.Counterexample, Kind: "allowed", Events: word}
		}
		if !xok {
			break
		}
		if !x.TransitionOutput.Equal(y.TransitionOutput) {
			return Contrast{Verdict: verify.Counterexample, Kind: "output", Events: word}
		}
		if p.Kind != "pre" {
			break
		}
		i, left, right = p.Child, x.To, y.To
	}
	return Contrast{Verdict: verify.Unsupported, Reason: "predicate failed to distinguish on replay"}
}
