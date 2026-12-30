package verification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/verify"
	c "github.com/reoring/go4t/verify/conformance"
)

// Conformance compiles a frozen model and generates its transition cover.
// Only complete model generation returns a suite. The optional contract gate
// is independent of that result; no implementation is run or certified here.
func Conformance(ctx context.Context, req ConformanceRequest) (ConformanceReport, *c.Suite, error) {
	plan, err := resolveConformance(req)
	if err != nil {
		return ConformanceReport{}, nil, err
	}
	id := c.Identity{Name: req.Name, Tool: req.Tool}
	if !contract.ValidBuild(id.Tool) || !contract.ValidSHA256(req.SourceDigest) {
		return ConformanceReport{}, nil, errors.New("conformance requires an immutable tool build and source digest")
	}
	limits := req.Limits
	if limits.States < 0 || limits.Edges < 0 || limits.Depth < -1 || limits.Steps < 0 || limits.Timeout < 0 {
		return ConformanceReport{}, nil, errors.New("invalid conformance limits")
	}
	if in := req.Contract; in != nil {
		if in.Target != req.Name {
			return ConformanceReport{}, nil, fmt.Errorf("contract target %q does not match %q", in.Target, req.Name)
		}
		if !contract.ValidSHA256(in.Digest) {
			return ConformanceReport{}, nil, errors.New("invalid conformance contract digest")
		}
		if err := in.ValidateSelectors(plan.Events); err != nil {
			return ConformanceReport{}, nil, err
		}
		id.Contract = in.Digest
	}
	module, err := driver.New()
	if err != nil {
		return ConformanceReport{}, nil, err
	}
	defer module.Close()
	env, err := modelEnvironment(ctx, module.Dir)
	if err != nil {
		return ConformanceReport{}, nil, err
	}
	id.Subject = contract.Fingerprint("go4t-conformance-v1", req.SourceDigest, id.Tool, id.Name, string(env), id.Contract,
		strconv.Itoa(limits.States), strconv.Itoa(limits.Edges), strconv.Itoa(limits.Depth), strconv.Itoa(limits.Steps),
		limits.Timeout.String(), contract.Fingerprint(plan.Events...))
	pkg, err := generate(module, req.Program)
	if err != nil {
		return ConformanceReport{}, nil, err
	}
	source, err := conformanceDriver(pkg.Exports, plan)
	if err != nil {
		return ConformanceReport{}, nil, err
	}
	input, err := json.Marshal(struct {
		Identity c.Identity
		Limits   c.Limits
	}{id, limits})
	if err != nil {
		return ConformanceReport{}, nil, err
	}
	var g c.Generation
	if err = module.Build(ctx, source); err == nil {
		timeout := limits.Timeout
		if timeout == 0 { // RunJSON always installs a deadline.
			timeout = math.MaxInt64
		}
		err = module.RunJSON(ctx, timeout, input, &g)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		g = c.Generation{Verdict: verify.Bounded, Reason: "execution timeout"}
	} else if err != nil {
		return ConformanceReport{}, nil, err
	}
	if err := validateConformanceResult(plan, id, limits, g); err != nil {
		return ConformanceReport{}, nil, fmt.Errorf("invalid conformance evidence: %w", err)
	}
	r := ConformanceReport{Identity: id, Verdict: g.Verdict, Reason: g.Reason}
	if g.Suite != nil {
		// The small report must not retain the graph or alias mutable counts.
		counts := g.Suite.Counts
		r.Counts, r.Digest = &counts, g.Suite.Digest
	}
	if req.Contract != nil {
		r.Contract = contract.NewReport(req.Contract, id.Tool, "explore")
		r.Contract.SubjectSHA256 = id.Subject
		contract.Evaluate(req.Contract, r.Contract, r.Verdict)
	}
	return r, g.Suite, nil
}

func validateConformanceResult(p conformancePlan, id c.Identity, limits c.Limits, g c.Generation) error {
	s := g.Suite
	switch g.Verdict {
	case verify.Bounded, verify.Unknown, verify.Unsupported:
		if g.Reason == "" || s != nil {
			return errors.New("missing diagnostic or unexpected partial suite")
		}
		return nil
	case verify.Exhaustive:
		if g.Reason != "" || s == nil || s.Identity != id || !slices.Equal(s.Alphabet, p.Events) {
			return errors.New("missing suite or changed model identity or alphabet")
		}
	default:
		return errors.New("invalid model generation verdict")
	}
	// Validate recomputes all five counts, BFS order, paths and digest. The
	// trusted pin is published separately only after checking the typed plan.
	if err := s.Validate(s.Digest); err != nil {
		return err
	}
	n := s.Counts
	if limits.States > 0 && n.States > limits.States || limits.Edges > 0 && n.Transitions > limits.Edges || limits.Steps > 0 && n.Steps > limits.Steps {
		return errors.New("suite exceeded generation limits")
	}
	// Depth bounds discovery, not an edge back to an already known state.
	depth, end, discovered := 0, 1, 1
	for i, row := range s.Rows {
		if i == end {
			depth, end = depth+1, discovered
		}
		if limits.Depth >= 0 && depth > limits.Depth {
			return errors.New("suite exceeded depth limit")
		}
		if p.Allowed == "" && len(row.Edges) != len(p.Events) {
			return errors.New("missing unguarded transition")
		}
		if len(row.State) != len(p.fields) {
			return errors.New("wrong observation schema")
		}
		for _, f := range p.fields {
			v := row.State[f.name]
			if f.labels == nil && v != "true" && v != "false" || f.labels != nil && !slices.Contains(f.labels, v) {
				return fmt.Errorf("invalid observation field %q", f.name)
			}
		}
		for _, edge := range row.Edges {
			discovered = max(discovered, edge.To+1)
			if (edge.Cost != nil) != (p.Cost != "") || edge.Cost != nil && *edge.Cost > math.MaxInt64 {
				return errors.New("missing or invalid model cost")
			}
			for _, mark := range edge.Marks {
				if mark != (c.Mark{Kind: p.marks[mark.Name], Name: mark.Name}) {
					return errors.New("invalid model checkpoint")
				}
			}
		}
	}
	return nil
}
