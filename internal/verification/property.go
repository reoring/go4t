package verification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"strconv"
	"strings"
	"time"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/property"
)

const (
	MaxPropertyTrials    = 100000
	PropertyShrinkBudget = 4096
	propertyArtifact     = "go4t-property-v1"
)

type PropertyOptions struct {
	Name         string        `json:"property"`
	Seed         int64         `json:"seed"`
	Trials       int           `json:"trials"`
	ShrinkBudget int           `json:"shrink_budget"`
	Timeout      time.Duration `json:"timeout"`
}

type PropertyRequest struct {
	PropertyOptions
	Program            *types.Program
	SourceDigest, Tool string
	Replay             *PropertyReport
}

type PropertyReport struct {
	property.Result
	PropertyOptions
	Artifact     string `json:"artifact"`
	Precondition string `json:"precondition,omitempty"`
	Tool         string `json:"tool"`
	SourceDigest string `json:"model_sha256"`
	Subject      string `json:"subject_sha256"`
	Protocol     string `json:"protocol_sha256"`
	Replay       bool   `json:"replay"`
}

// The selector is an entry-module declaration, not an expression or a Go
// export spelling. Keep the precondition on the same directive so another
// property's guard can never be inherited by accident.
type propertyPlan struct {
	name, guard string
	predicate   *types.FuncInfo
}

func resolveProperty(p *types.Program, name string) (propertyPlan, error) {
	var plan propertyPlan
	if p == nil || len(p.Modules) == 0 {
		return plan, errors.New("expected a checked property model")
	}
	entry := p.Modules[len(p.Modules)-1]
	seen := make(map[string]bool)
	for _, file := range entry.Files {
		for _, comment := range file.Comments {
			text := strings.TrimSpace(strings.TrimPrefix(comment.Text, "//"))
			fields := strings.Fields(text)
			if len(fields) == 0 || fields[0] != "go4t:property" {
				continue
			}
			if comment.Trailing || (len(fields) != 2 && (len(fields) != 4 || fields[2] != "requires")) ||
				!token.IsIdentifier(fields[1]) || fields[1] == "_" || len(fields) == 4 && (!token.IsIdentifier(fields[3]) || fields[3] == "_") {
				return plan, fmt.Errorf("%s:%s: expected standalone //go4t:property NAME [requires PREDICATE]", file.Name, comment.Pos)
			}
			if seen[fields[1]] {
				return plan, fmt.Errorf("%s:%s: duplicate //go4t:property %s", file.Name, comment.Pos, fields[1])
			}
			seen[fields[1]] = true
			if fields[1] == name {
				plan.name = fields[1]
				if len(fields) == 4 {
					plan.guard = fields[3]
				}
			}
		}
	}
	if plan.name == "" {
		return plan, fmt.Errorf("missing //go4t:property %s in the model package", name)
	}
	for _, selector := range []string{plan.name, plan.guard} {
		if selector == "" {
			continue
		}
		f := propertyFunction(p, selector, types.Bool)
		if f == nil {
			return plan, fmt.Errorf("expected public monomorphic Bool predicate %q in the model package", selector)
		}
		if selector == plan.name {
			plan.predicate = f
		}
	}
	return plan, nil
}

// Checks, preconditions and guide metrics must bind to actual public model
// declarations, never expressions, imported identifiers or Go wrapper names.
func propertyFunction(p *types.Program, name string, result types.Type) *types.FuncInfo {
	if strings.HasPrefix(name, "_") || name == "main" {
		return nil
	}
	entry := p.Modules[len(p.Modules)-1]
	for id, f := range p.Funcs {
		if p.Owners[id] == entry.Path && p.ModuleNames[id] == name && f.Constant == nil && f.Decl.Extern == nil &&
			len(f.Scheme.TParams) == 0 && len(f.Scheme.Constraints) == 0 && types.Unalias(f.Scheme.Type.Ret) == result {
			return f
		}
	}
	return nil
}

func CheckProperty(ctx context.Context, req PropertyRequest) (PropertyReport, error) {
	r := PropertyReport{PropertyOptions: req.PropertyOptions, Tool: req.Tool, SourceDigest: req.SourceDigest, Artifact: propertyArtifact, Replay: req.Replay != nil}
	if req.Trials <= 0 || req.Trials > MaxPropertyTrials || req.Timeout <= 0 || req.ShrinkBudget != 0 && req.ShrinkBudget != PropertyShrinkBudget {
		return r, errors.New("invalid property campaign limits")
	}
	if old := req.Replay; old != nil && (old.Artifact != r.Artifact || old.Replay || old.SourceDigest != r.SourceDigest || old.Tool != r.Tool || old.PropertyOptions != r.PropertyOptions) {
		return r, fmt.Errorf("%w: stale property witness; expected original model, tool and campaign", decision.ErrDrift)
	}
	plan, err := resolveProperty(req.Program, req.Name)
	if err != nil {
		return r, err
	}
	module, err := driver.New()
	if err != nil {
		return r, err
	}
	defer module.Close()
	env, err := modelEnvironment(ctx, module.Dir)
	if err != nil {
		return r, err
	}
	r.Precondition = plan.guard
	r.Subject = contract.Fingerprint(propertyArtifact, req.Tool, req.SourceDigest, string(env))
	r.Protocol = contract.Fingerprint(propertyArtifact, plan.name, plan.guard, strconv.FormatInt(req.Seed, 10), strconv.Itoa(req.Trials), strconv.Itoa(req.ShrinkBudget), req.Timeout.String())
	opts := property.Options{Seed: req.Seed, Trials: req.Trials, ShrinkBudget: req.ShrinkBudget}
	if old := req.Replay; old != nil {
		if old.Subject != r.Subject || old.Protocol != r.Protocol || old.Precondition != r.Precondition || !old.validFailure() {
			return r, fmt.Errorf("%w: expected original property subject, protocol and counterexample", decision.ErrDrift)
		}
		choices := old.Choices
		if choices == nil { // An empty tape must survive the JSON boundary as [], not null.
			choices = []decision.Choice{}
		}
		opts = property.Options{Replay: &choices}
	}
	pkg, err := generate(module, req.Program)
	if err != nil {
		return r, err
	}
	source, err := propertyDriver(pkg, plan)
	if err != nil {
		return r, err
	}
	if err := module.Build(ctx, source); err != nil {
		return r, err
	}
	input, err := json.Marshal(struct {
		Subject, Protocol string
		Options           property.Options
	}{r.Subject, r.Protocol, opts})
	if err != nil {
		return r, err
	}
	var reply struct {
		property.Result
		Error string
	}
	if err := module.RunJSON(ctx, req.Timeout, input, &reply); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			r.Result = property.Result{Verdict: verify.Bounded, Reason: "execution timeout"}
			return r, nil
		}
		return r, err
	}
	if reply.Error != "" {
		return r, errors.New(reply.Error)
	}
	r.Result = reply.Result
	if r.Replay && !r.validFailure() {
		return r, fmt.Errorf("%w: property failure not reproduced", decision.ErrDrift)
	}
	switch r.Verdict {
	case verify.Counterexample:
		if !r.validFailure() {
			return r, errors.New("invalid property counterexample")
		}
	case verify.Tested:
		if r.Fresh != req.Trials || r.Accepted <= 0 || r.Rejected < 0 || r.Accepted+r.Rejected != r.Fresh || r.Failure != nil || r.Reason != "" {
			return r, errors.New("invalid property test coverage")
		}
	case verify.Unknown, verify.Bounded:
		if r.Reason == "" || r.Failure != nil || r.Minimal {
			return r, errors.New("invalid incomplete property result")
		}
	default:
		return r, errors.New("invalid property verdict")
	}
	return r, nil
}

func (r PropertyReport) validFailure() bool {
	want := verify.FailureID{Domain: "property", Property: r.Name, Kind: "PREDICATE_FALSE"}
	if r.Verdict != verify.Counterexample || r.Failure == nil || *r.Failure != want || r.Reason != "" || r.Regressions != 0 {
		return false
	}
	if r.Replay {
		return r.Fresh == 0 && r.Accepted == 1 && r.Rejected == 0 && r.Probes == 0 && !r.Minimal
	}
	if r.Fresh < 1 || r.Fresh > r.Trials || r.Accepted < 1 || r.Accepted > r.Fresh || r.Rejected != r.Fresh-r.Accepted {
		return false
	}
	if r.ShrinkBudget == 0 {
		return !r.Minimal && r.Probes == 0
	}
	return r.Minimal && r.Probes >= 2 && r.Probes <= r.ShrinkBudget
}
