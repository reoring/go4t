package verification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/reach"
)

type HistoryReport struct {
	reach.HistoryReport
	Subject    string        `json:"subject_sha256"`
	Alphabet   []string      `json:"alphabet"`
	StateLimit int           `json:"state_limit"`
	DepthLimit int           `json:"depth_limit"`
	Timeout    time.Duration `json:"timeout"`
}

// History binds one monitor and the ordinary model's transition selectors
// into a private driver. The source pin includes the facts and their prices.
func History(ctx context.Context, req ReachRequest) (HistoryReport, error) {
	var r HistoryReport
	limits := req.Limits
	if limits.States <= 0 || limits.Timeout <= 0 || limits.Depth < -1 {
		return r, errors.New("history requires positive states and timeout, and depth >= -1")
	}
	if !contract.ValidSHA256(req.SourceDigest) || req.Tool == "" {
		return r, errors.New("history requires source and tool pins")
	}
	plan, err := resolveHistory(req)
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
	r.Subject = contract.Fingerprint("go4t-history-v1", req.Tool, req.SourceDigest, string(env), plan.name,
		strconv.Itoa(limits.States), strconv.Itoa(limits.Depth), limits.Timeout.String(), contract.Fingerprint(r.Alphabet...))
	pkg, err := generate(module, req.Program)
	if err != nil {
		return r, err
	}
	source, err := historyDriver(pkg.Exports, plan)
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
		r.Scope, r.Traversal, r.Reason = plan.name, verify.Bounded, "execution timeout"
		r.Status, r.Projection = reach.Bounded, "UNKNOWN"
		return r, nil
	}
	if err != nil {
		return r, err
	}
	if err := contract.DecodeStrict(result, &r.HistoryReport); err != nil {
		return r, fmt.Errorf("invalid history evidence: %w", err)
	}
	if err := r.validate(plan); err != nil {
		return r, fmt.Errorf("invalid history evidence: %w", err)
	}
	return r, nil
}

func historyDriver(exports codegen.ExportTable, p historyPlan) (string, error) {
	binding, err := temporalBinding(exports, p.model)
	if err != nil {
		return "", err
	}
	fn := exports.Functions
	for _, role := range p.roles() {
		if !token.IsIdentifier(fn[role.name]) || !token.IsExported(fn[role.name]) {
			return "", fmt.Errorf("no exported go4t function %q", role.name)
		}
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
	fmt.Fprintf(&b, ` type memory = candidate.History
 h := reach.Monitor[state,memory]{
  Scope: %q, Initial: candidate.%s,
  Update: func(h memory, s state, i int, next state) memory { return candidate.%s(h, s, events[i], next) },
  Valid: func(h memory, s state, i int, next state) bool { return candidate.%s(h, s, events[i], next) },
`, p.name, fn[p.initial], fn[p.update], fn[p.valid])
	if p.known != "" {
		fmt.Fprintf(&b, "  Known: candidate.%s,\n", fn[p.known])
	}
	if len(p.facts) != 0 {
		b.WriteString("  Facts: []reach.HistoryFact[state,memory]{\n")
		for _, f := range p.facts {
			fmt.Fprintf(&b, "   {Name:%q, Cost:%d, Value:candidate.%s},\n", f.name, f.cost, fn[f.name])
		}
		b.WriteString("  },\n")
	}
	b.WriteString(` }
 result := reach.SearchHistory(context.Background(), m, h, limits)
 if err := json.NewEncoder(os.Stdout).Encode(result); err != nil { panic(err) }
}
`)
	return b.String(), nil
}

func (r HistoryReport) validate(p historyPlan) error {
	if r.Scope != p.name || r.States > uint64(r.StateLimit) || r.UnknownStates > r.States || r.Taken > r.Edges ||
		r.Edges > r.States*uint64(len(r.Alphabet)) || p.known == "" && r.UnknownStates != 0 || p.model.Taken == "" && r.Taken != r.Edges {
		return errors.New("inconsistent product coverage")
	}
	closed := r.Traversal == verify.Exhaustive && r.UnknownStates == 0
	status := reach.Unknown
	switch r.Traversal {
	case verify.Exhaustive:
		if r.States == 0 || r.Reason != "" || p.model.Allowed == "" && r.Edges != r.States*uint64(len(r.Alphabet)) ||
			(r.UnknownStates > 0) != (r.UnknownWitness != nil) {
			return errors.New("incomplete history traversal")
		}
		if closed {
			status = reach.Satisfied
		}
	case verify.Bounded:
		status = reach.Bounded
	case verify.Unsupported, verify.Unknown:
		if r.Witness != nil || r.UnknownWitness != nil || len(r.Pairs) != 0 {
			return errors.New("unconfirmed history evidence")
		}
	default:
		return errors.New("invalid history traversal")
	}
	if r.Traversal != verify.Exhaustive && r.Reason == "" {
		return errors.New("missing history diagnostic")
	}
	var names map[string]bool
	if r.Witness != nil || r.UnknownWitness != nil {
		names = make(map[string]bool, len(r.Alphabet))
		for _, e := range r.Alphabet {
			names[e] = true
		}
	}
	validPath := func(path []string) bool {
		return path != nil && uint64(len(path)) <= r.States && (r.DepthLimit < 0 || len(path) <= r.DepthLimit) &&
			!slices.ContainsFunc(path, func(e string) bool { return !names[e] })
	}
	if r.Witness != nil {
		if len(r.Witness.Events) == 0 || !validPath(r.Witness.Events) {
			return errors.New("invalid history violation")
		}
		status = reach.Violated
	}
	if r.Status != status || r.UnknownWitness != nil && (r.UnknownStates == 0 || !validPath(r.UnknownWitness.Events)) {
		return errors.New("inconsistent history status")
	}
	projection := "UNKNOWN"
	if len(r.Pairs) > 0 {
		projection = "INSUFFICIENT"
	} else if closed {
		projection = "SUFFICIENT"
	}
	if r.Projection != projection || r.PairsBounded && len(r.Pairs) == 0 {
		return errors.New("inconsistent history projection")
	}
	for _, pair := range r.Pairs {
		if r.Witness == nil || !validPath(pair.Left) || !validPath(pair.Right) || len(pair.Right) == 0 || slices.Equal(pair.Left, pair.Right) {
			return errors.New("invalid history pair")
		}
	}
	want := closed && !r.PairsBounded && len(r.Pairs) != 0 && len(p.facts) != 0
	if want != (r.Refinement != nil || r.RefinementError != "") || r.Refinement != nil && r.RefinementError != "" {
		return errors.New("missing or unexpected history refinement")
	}
	if s := r.Refinement; s != nil {
		if s.Work < 0 || s.Work > reach.HistoryObservationLimit || s.Complete && s.Bounded || s.Complete != (len(s.Fields) > 0) {
			return errors.New("inconsistent refinement result")
		}
		costs := make(map[string]uint64, len(p.facts))
		for _, f := range p.facts {
			costs[f.name] = f.cost
		}
		var sum uint64
		for i, name := range s.Fields {
			cost := costs[name]
			if cost == 0 || cost > math.MaxUint64-sum || i > 0 && name <= s.Fields[i-1] {
				return errors.New("invalid refinement fields")
			}
			sum += cost
		}
		if sum != s.Cost {
			return errors.New("invalid refinement cost")
		}
	}
	return nil
}
