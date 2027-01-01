package scalarsynth

import (
	"context"

	"github.com/reoring/go4t/internal/synth"
	"github.com/reoring/go4t/verify/smt"
)

func scalarRequest(ctx context.Context, input *synth.Input, depth int) (request, error) {
	if depth < 0 || depth > MaxDepth {
		return request{}, failure("input", "INVALID", "expected depth in 0..%d", MaxDepth)
	}
	if err := ctx.Err(); err != nil {
		return request{}, failure("input", "UNKNOWN", "%w", err)
	}
	return lowerInput(ctx, input)
}

// Synthesize accepts the output of synth.CheckInput. It returns no partial
// program, even if a previously successful gate has produced usable bytes.
func Synthesize(ctx context.Context, input *synth.Input, depth int) (*Result, error) {
	r, err := scalarRequest(ctx, input, depth)
	if err != nil {
		return nil, err
	}
	c := r.definitions
	var checks []Obligation
	candidate, err := selectBody(c, r.chooseAny, depth, &checks)
	if err != nil {
		return nil, err
	}
	// Derivation is not permission to replace the original requirements.
	spec, err := deriveSpec(c, r.chooseAny, &checks)
	if err != nil {
		return nil, err
	}
	source, err := certify(r, candidate, &checks)
	if err != nil {
		return nil, err
	}
	data, err := encode(c, candidate)
	if err != nil {
		return nil, failure("ir", "UNKNOWN", "encode: %w", err)
	}
	if err := verifyIR(c, source, data, &checks); err != nil {
		return nil, err
	}
	return &Result{Source: source, IR: data, Spec: spec, Checks: checks}, nil
}

func verifyIR(c contract, source, data []byte, checks *[]Obligation) error {
	difference, err := compareIR(c, source, data)
	if err != nil {
		return failure("ir", "UNKNOWN", "cannot compare artifacts: %w", err)
	}
	switch answer := c.refute(checks, "source-ir", c.name, 0, difference); answer.Status {
	case smt.UNSAT:
		return nil
	case smt.SAT:
		// A symbolic difference rejects the artifacts. It is not a replayed
		// executable counterexample or a conflict in the user's definition.
		return failure("ir", "UNKNOWN", "source and IR differ in model %v", answer.Model)
	default:
		return failure("ir", "UNKNOWN", "%s", answer.Reason)
	}
}
