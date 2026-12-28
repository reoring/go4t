package synth

import (
	"math/bits"
	"slices"

	"github.com/reoring/go4t/ast"
)

const cutPolarity = "false on all-false upstream"

// planChoices runs only after Analyze has solved the full contract. Leave the
// choice between the two bodies to the emitter, which also knows proof costs.
func planChoices(t *Table) ([]decisionPlan, error) {
	if len(t.Target.Params) != 1 || len(t.Axes) == 0 || slices.ContainsFunc(t.Axes, func(a Axis) bool {
		return a.Field == "" || a.Type != "Bool"
	}) {
		return nil, &Failure{Phase: "planning", Outcome: "UNSUPPORTED", Err: analysisError(t.Target,
			"UNSUPPORTED: --plan auto requires a single nonempty record of Bool fields")}
	}
	plans, err := booleanPlans(t)
	if err != nil {
		return nil, &Failure{Phase: "planning", Outcome: "UNKNOWN", Err: err}
	}
	return plans, nil
}

func booleanPlans(t *Table) ([]decisionPlan, error) {
	// Preflight all shifts below: each subset has at most this many bits,
	// and every cut's two independent dimensions multiply to at most maxRows.
	if len(t.Axes) >= bits.Len(uint(maxRows)) || len(t.Results) != 1<<len(t.Axes) ||
		!slices.Equal(t.Domains["Bool"], []string{"false", "true"}) {
		return nil, analysisError(t.Target, "UNKNOWN: internal error: invalid Bool table dimensions or domain")
	}
	report := PlanReport{Rows: len(t.Results), Axes: make([]string, len(t.Axes))}
	fields := make(map[string]int, len(t.Axes))
	var support int
	for i, a := range t.Axes {
		if a.Stride != len(t.Results)>>(i+1) || a.Parameter != t.Target.Params[0].Name || fields[a.Field] != 0 {
			return nil, analysisError(t.Target, "UNKNOWN: internal error: invalid Bool axis %s", a.Field)
		}
		report.Axes[i] = a.Field
		fields[a.Field] = 1 << i
		if supportWitness(t.Results, a.Stride) < 0 {
			report.Unused = append(report.Unused, a.Field)
		} else {
			support |= 1 << i
		}
	}
	kept := rowMask(t.Axes, support)
	rows := t.Results
	if kept != len(rows)-1 {
		rows = make([]string, 0, 1<<bits.OnesCount(uint(support)))
		for i, result := range t.Results {
			// Representatives (dropped bits false) occur in projection order.
			if i&kept == i {
				rows = append(rows, result)
			} else if t.Results[i&kept] != result {
				return nil, analysisError(t.Target, "UNKNOWN: internal error: projection mismatch at row %d", i)
			}
		}
	}

	budget := maxNodes - 1 // target block
	if t.rules != nil {
		budget -= t.rules.nodes
	}
	e := emitter{Table: t, remaining: budget}
	values, split := e.split("Bool")
	fieldNodes := split + 1 // projection in addition to receiver
	wireNodes := split - 1  // selector tree pays for its own root
	flat := treeCost(rows, fieldNodes)
	masks, err := cutProposals(t, fields, support, len(rows))
	if err != nil {
		return nil, err
	}
	report.Masks = min(len(masks), maxCutMasks, maxVectorEntries/len(rows))
	report.Truncated = report.Masks < len(masks)
	best := bestCut(t, kept, masks[:report.Masks], fieldNodes, wireNodes)

	var plans []decisionPlan
	if flat.nodes <= budget {
		p := report
		p.Shape, p.TableSizes = "flat", []int{len(rows)}
		p.Rest = planFields(t.Axes, support)
		switch {
		case report.Masks == 0:
			p.Reason = "no proposed cut saves table entries"
		case best.mask == 0:
			p.Reason = "no exact Boolean cut among attempted masks"
		case best.nodes > budget:
			p.Reason = "exact cut exceeds generated node limit"
		default:
			p.Reason = "flat preferred after defining proof costs"
		}
		root, err := e.decision(projectAxes(t.Axes, support), rows)
		if err != nil {
			return nil, err
		}
		if budget-e.remaining != flat.nodes {
			return nil, analysisError(t.Target, "UNKNOWN: internal error: flat decision cost mismatch")
		}
		plans = append(plans, decisionPlan{Root: root, Report: p})
	}
	if best.mask != 0 && best.nodes <= budget {
		e.remaining = budget - wireNodes
		selector, err := e.decision(projectAxes(t.Axes, best.mask), best.selector)
		if err != nil {
			return nil, err
		}
		rest := support &^ best.mask
		axes := projectAxes(t.Axes, rest)
		root := &ast.Match{Scrut: selector, Arms: make([]ast.Arm, len(values))}
		for i, value := range values {
			body, err := e.decision(axes, best.residual[i])
			if err != nil {
				return nil, err
			}
			root.Arms[i] = ast.Arm{Pat: pattern(value), Body: body}
		}
		if budget-e.remaining != best.nodes {
			return nil, analysisError(t.Target, "UNKNOWN: internal error: cut decision cost mismatch")
		}
		p := report
		p.Shape, p.Polarity = "cut", cutPolarity
		p.Cut, p.Rest = planFields(t.Axes, best.mask), planFields(t.Axes, rest)
		p.TableSizes = []int{len(best.selector), 2 * len(best.residual[0])}
		plans = append(plans, decisionPlan{Root: root, Report: p})
	}
	if len(plans) == 0 {
		return nil, nodeLimit(t.Target)
	}
	return plans, nil
}

// The first differing pair is (row, row+stride); -1 proves independence in
// every context, including ones not reached by a particular defining guard.
func supportWitness(rows []string, stride int) int {
	for i, result := range rows {
		if i&stride == 0 && rows[i+stride] != result {
			return i
		}
	}
	return -1
}

// Proposal bit i always means declaration i. In a row number it is the
// original stride instead: the last declaration varies fastest.
func rowMask(axes []Axis, mask int) int {
	var rows int
	for i, a := range axes {
		if mask&(1<<i) != 0 {
			rows |= a.Stride
		}
	}
	return rows
}

func planFields(axes []Axis, mask int) []string {
	names := make([]string, 0, bits.OnesCount(uint(mask)))
	for i, a := range axes {
		if mask&(1<<i) != 0 {
			names = append(names, a.Field)
		}
	}
	return names
}

// Only local strides change. decision still emits the original parameter
// and direct field projections, never a smaller public record.
func projectAxes(axes []Axis, mask int) []Axis {
	if mask == 1<<len(axes)-1 {
		return axes
	}
	width := bits.OnesCount(uint(mask))
	out := make([]Axis, 0, width)
	for i, a := range axes {
		if mask&(1<<i) != 0 {
			a.Stride = 1 << (width - len(out) - 1)
			out = append(out, a)
		}
	}
	return out
}
