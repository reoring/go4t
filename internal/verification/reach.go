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

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/reach"
)

type ReachRequest struct {
	Modules                  []*ast.Module
	Program                  *types.Program
	Name, SourceDigest, Tool string
	Limits                   verify.Limits
}

type ReachReport struct {
	reach.Report
	Subject    string        `json:"subject_sha256"`
	Alphabet   []string      `json:"alphabet"`
	StateLimit int           `json:"state_limit"`
	DepthLimit int           `json:"depth_limit"`
	Timeout    time.Duration `json:"timeout"`
}

// Reach compiles all obligations into one private model driver. Only the
// bounds cross stdin; neither identifiers nor predicates come from JSON.
func Reach(ctx context.Context, req ReachRequest) (ReachReport, error) {
	var r ReachReport
	limits := req.Limits
	if limits.States <= 0 || limits.Timeout <= 0 || limits.Depth < -1 {
		return r, errors.New("reach requires positive states and timeout, and depth >= -1")
	}
	plan, err := resolveReach(req)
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
	r.Alphabet = plan.model.Events
	r.StateLimit, r.DepthLimit, r.Timeout = limits.States, limits.Depth, limits.Timeout
	r.Subject = contract.Fingerprint("go4t-reach-v1", req.Tool, req.SourceDigest, string(env), plan.name,
		strconv.Itoa(limits.States), strconv.Itoa(limits.Depth), limits.Timeout.String(), contract.Fingerprint(r.Alphabet...))
	pkg, err := generate(module, req.Program)
	if err != nil {
		return r, err
	}
	source, err := reachDriver(pkg.Exports, plan)
	if err != nil {
		return r, err
	}
	input, err := json.Marshal(limits)
	if err != nil {
		return r, err
	}
	if err := module.Build(ctx, source); err != nil {
		return r, err
	}
	var result json.RawMessage
	err = module.RunJSON(ctx, limits.Timeout, input, &result)
	if errors.Is(err, context.DeadlineExceeded) {
		// A hard timeout can interrupt the driver before it writes anything.
		// Preserve the declarations but attribute no observations to it.
		r.Scope, r.Traversal, r.Reason = plan.name, verify.Bounded, "execution timeout"
		r.Sites = make(map[string]reach.Result, len(plan.sites))
		for _, site := range plan.sites {
			r.Sites[site.name] = reach.Result{Kind: site.kind, Status: reach.Bounded}
		}
		return r, nil
	}
	if err != nil {
		return r, err
	}
	if err := contract.DecodeStrict(result, &r.Report); err != nil {
		return r, fmt.Errorf("invalid reach evidence: %w", err)
	}
	if r.Scope != plan.name || len(r.Sites) != len(plan.sites) || r.States > uint64(limits.States) ||
		r.Taken > r.Edges || r.Edges > r.States*uint64(len(r.Alphabet)) {
		return r, errors.New("invalid reach coverage")
	}
	switch r.Traversal {
	case verify.Exhaustive:
		if r.States == 0 || r.Reason != "" || plan.model.Allowed == "" && r.Edges != r.States*uint64(len(r.Alphabet)) {
			return r, errors.New("incomplete reach traversal")
		}
	case verify.Bounded, verify.Unknown, verify.Unsupported:
		if r.Reason == "" {
			return r, errors.New("missing reach diagnostic")
		}
	default:
		return r, errors.New("invalid reach traversal")
	}
	for _, site := range plan.sites {
		v := r.Sites[site.name]
		if v.Kind != site.kind || v.Status == "" || v.Hits > v.Checks || v.Checks > r.States ||
			v.Witness != nil && (v.Witness.Events == nil || v.Witness.Run != "" || v.Witness.Observation != 0) {
			return r, fmt.Errorf("invalid reach evidence for %q", site.name)
		}
	}
	return r, nil
}

func reachDriver(exports codegen.ExportTable, plan reachPlan) (string, error) {
	binding, err := temporalBinding(exports, plan.model)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(driver.Head + `import (
 "context"
 "github.com/reoring/go4t/verify/reach"
 "github.com/reoring/go4t/verify/temporal"
)
func main() {
 var limits verify.Limits
 if err := json.NewDecoder(os.Stdin).Decode(&limits); err != nil { panic(err) }
` + binding)
	fmt.Fprintf(&b, " p, err := reach.NewPlan[state](%q,\n", plan.name)
	for _, site := range plan.sites {
		fmt.Fprintf(&b, "  reach.Site[state]{Name:%q, Kind:%q, Event:%q,", site.name, site.kind, site.event)
		for _, pred := range []struct{ field, name string }{{"When", site.when}, {"Check", site.check}} {
			if pred.name == "" {
				continue
			}
			fn := exports.Functions[pred.name]
			if !token.IsIdentifier(fn) || !token.IsExported(fn) {
				return "", fmt.Errorf("no exported go4t function %q", pred.name)
			}
			fmt.Fprintf(&b, "%s:candidate.%s,", pred.field, fn)
		}
		b.WriteString("},\n")
	}
	b.WriteString(` )
 if err != nil { panic(err) }
 result := reach.Search(context.Background(), p, m, limits)
 if err := json.NewEncoder(os.Stdout).Encode(result); err != nil { panic(err) }
}
`)
	return b.String(), nil
}
