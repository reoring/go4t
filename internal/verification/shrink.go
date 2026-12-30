package verification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/shrink"
)

type ShrinkRequest struct {
	Program            *types.Program
	Invariant          string
	SourceDigest, Tool string
	Events             []string
	Budget             int
	Timeout            time.Duration
}

type ShrinkReport struct {
	Verdict  verify.Verdict `json:"verdict"`
	Reason   string         `json:"reason,omitempty"`
	Subject  string         `json:"subject_sha256"`
	Protocol string         `json:"protocol_sha256"`
	Calls    int            `json:"calls"`
	Minimal  bool           `json:"minimal"`
	*ShrinkWitness
}

// Only the final confirming replay supplies a witness and its state count.
type ShrinkWitness struct {
	Events  []string         `json:"events"`
	Checked uint64           `json:"checked"`
	Failure verify.FailureID `json:"failure"`
}

// Shrink attributes a fresh safety replay, not the uncontracted input file.
// The original, deletion probes and confirmation run in one private driver.
func Shrink(ctx context.Context, req ShrinkRequest) (ShrinkReport, error) {
	var report ShrinkReport
	if !contract.ValidBuild(req.Tool) || !contract.ValidSHA256(req.SourceDigest) || req.Budget < 1 || req.Timeout <= 0 {
		return report, errors.New("shrink requires a pinned tool and model and positive bounds")
	}
	module, err := driver.New()
	if err != nil {
		return report, err
	}
	defer module.Close()
	pkg, err := generate(module, req.Program)
	if err != nil {
		return report, err
	}
	fn := pkg.Exports.Functions
	for _, name := range []string{"initial", "step", req.Invariant} {
		if fn[name] == "" {
			return report, fmt.Errorf("no exported go4t function %q", name)
		}
	}
	events := pkg.Exports.Variants["Event"]
	if len(events) == 0 {
		return report, errors.New("UNSUPPORTED: expected a nullary Event enum")
	}
	names := make([]string, len(events))
	known := make(map[string]bool, len(events))
	var alphabet strings.Builder
	for i, e := range events {
		if !e.Enum || known[e.Source] {
			return report, fmt.Errorf("UNSUPPORTED: invalid Event constructor %q", e.Source)
		}
		known[e.Source], names[i] = true, e.Source
		fmt.Fprintf(&alphabet, "candidate.%s,", e.Name)
	}
	// Reject invalid suffixes before even calling initial. Replay also
	// resolves each whole candidate against the compiled enum.
	for _, name := range req.Events {
		if !known[name] {
			return report, fmt.Errorf("shrink: unknown event %q", name)
		}
	}
	env, err := modelEnvironment(ctx, module.Dir)
	if err != nil {
		return report, err
	}
	report.Subject = contract.Fingerprint("go4t-safety-model-v1", req.SourceDigest, req.Tool, string(env))
	report.Protocol = contract.Fingerprint("go4t-safety-shrink-v1", req.Invariant,
		strconv.Itoa(req.Budget), req.Timeout.String(), contract.Fingerprint(names...))
	failure := verify.FailureID{Domain: "safety", Property: req.Invariant, Kind: "INVARIANT_VIOLATED"}
	input, err := json.Marshal(struct {
		Subject, Protocol string
		Failure           verify.FailureID
		Events            []string
		Budget            int
	}{report.Subject, report.Protocol, failure, req.Events, req.Budget})
	if err != nil {
		return report, err
	}
	source := fmt.Sprintf(shrinkDriver, alphabet.String(), fn["initial"], fn["step"], fn[req.Invariant])
	if err := module.Build(ctx, source); err != nil {
		return report, err
	}
	var out struct {
		Result  shrink.Result[[]string]
		Last    verify.Report
		Reason  string
		Bounded bool
	}
	err = module.RunJSON(ctx, req.Timeout, input, &out)
	if errors.Is(err, context.DeadlineExceeded) {
		report.Verdict, report.Reason = verify.Bounded, "execution timeout"
		return report, nil
	}
	if err != nil {
		return report, err
	}
	r := out.Result
	report.Calls = r.Calls
	if out.Reason != "" {
		// Last may be an unconfirmed violation or just a rejected deletion.
		report.Verdict, report.Reason = verify.Unknown, out.Reason
		switch {
		case out.Bounded:
			report.Verdict = verify.Bounded
		case out.Last.Verdict == verify.Unsupported:
			report.Verdict = verify.Unsupported
		case r.Calls == 1 && out.Last.Verdict == verify.Tested:
			report.Verdict, report.Reason = verify.Tested, "witness does not violate the selected invariant"
		}
		return report, nil
	}
	want := verify.Assessment{Subject: report.Subject, Protocol: report.Protocol, Outcome: verify.Failed, Failure: failure}
	if !r.Minimal || r.Calls < 2 || r.Calls > req.Budget || !want.SameFailure(r.Assessment) ||
		out.Last.Verdict != verify.Counterexample || out.Last.Checked == 0 || !slices.Equal(out.Last.Events, r.Witness) {
		return report, errors.New("shrink: missing or mismatched final replay")
	}
	if r.Witness == nil {
		r.Witness = []string{}
	}
	report.Verdict, report.Minimal = verify.Counterexample, true
	report.ShrinkWitness = &ShrinkWitness{Events: r.Witness, Checked: out.Last.Checked, Failure: failure}
	return report, nil
}

const shrinkDriver = driver.Head + `import (
 "context"
 "errors"
 "github.com/reoring/go4t/explore"
 "github.com/reoring/go4t/verify/shrink"
)
func main() {
 var in struct { Subject, Protocol string; Failure verify.FailureID; Events []string; Budget int }
 if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil { panic(err) }
 events := []candidate.Event{%s}
 var out struct { Result shrink.Result[[]string]; Last verify.Report; Reason string; Bounded bool }
 probe := func(_ context.Context, path []string) (verify.Assessment, error) {
  a := verify.Assessment{Subject: in.Subject, Protocol: in.Protocol}
  out.Last = explore.Replay(candidate.%s(), events, candidate.%s, candidate.%s, path)
  switch out.Last.Verdict {
  case verify.Counterexample:
   a.Outcome, a.Failure = verify.Failed, in.Failure
  case verify.Tested:
   a.Outcome = verify.Passed
  default:
   return a, errors.New(out.Last.Reason)
  }
  return a, nil
 }
 var err error
 out.Result, err = shrink.Sequence(context.Background(), in.Events, probe, in.Budget)
 if err != nil { out.Reason, out.Bounded = err.Error(), errors.Is(err, shrink.ErrBudget) }
 if err := json.NewEncoder(os.Stdout).Encode(out); err != nil { panic(err) }
}
`
