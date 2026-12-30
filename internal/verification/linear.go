package verification

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"time"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/linear"
)

type LinearOptions struct {
	Configs int           `json:"configs"`
	Timeout time.Duration `json:"timeout"`
	Shrink  string        `json:"shrink,omitempty"`
}

type LinearRequest struct {
	Program            *types.Program
	SourceDigest, Tool string
	History            []byte
	LinearOptions
}

type LinearReport struct {
	linear.Result
	LinearOptions
	Artifact       string            `json:"artifact"`
	Scope          verify.Verdict    `json:"scope"`
	Tool           string            `json:"tool"`
	SourceDigest   string            `json:"model_sha256"`
	Subject        string            `json:"subject_sha256"`
	Protocol       string            `json:"protocol_sha256"`
	HistoryDigest  string            `json:"history_sha256"`
	Failure        *verify.FailureID `json:"failure,omitempty"`
	PrefixOutcome  linear.Outcome    `json:"prefix_outcome,omitempty"`
	PrefixReason   string            `json:"prefix_reason,omitempty"`
	WorkIncomplete bool              `json:"work_incomplete,omitempty"`
}

func Linearize(ctx context.Context, req LinearRequest) (LinearReport, error) {
	var report LinearReport
	if req.Configs <= 0 || req.Timeout <= 0 || req.Shrink != "" && req.Shrink != "prefix" {
		return report, errors.New("expected positive configs and timeout, optional --shrink prefix")
	}
	profile, err := resolveLinear(req.Program)
	if err != nil {
		return report, err
	}
	module, err := driver.New()
	if err != nil {
		return report, err
	}
	defer module.Close()
	env, err := modelEnvironment(ctx, module.Dir)
	if err != nil {
		return report, err
	}
	const artifact = "go4t-linearize-v1"
	digest := sha256.Sum256(req.History)
	protocol := contract.Fingerprint(artifact, "initial", "apply", strconv.Itoa(req.Configs), req.Timeout.String(), req.Shrink)
	report = LinearReport{
		Artifact: artifact, Scope: verify.Tested, LinearOptions: req.LinearOptions,
		Tool: req.Tool, SourceDigest: req.SourceDigest, HistoryDigest: hex.EncodeToString(digest[:]),
		Protocol: protocol, Subject: contract.Fingerprint(artifact, req.Tool, req.SourceDigest, string(env), protocol),
	}
	if reason := profile.invalidHistory(req.History); reason != "" {
		report.Result = linear.Result{Outcome: linear.Invalid, Reason: reason}
		return report, nil
	}
	pkg, err := generate(module, req.Program)
	if err != nil {
		return report, err
	}
	source, err := linearDriver(pkg.Exports, profile)
	if err != nil {
		return report, err
	}
	if err := module.Build(ctx, source); err != nil {
		return report, err
	}

	// Keep a completed full check even if the optional prefix process times
	// out. FirstBad charges its own full recheck against the remaining work.
	ctx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()
	run := func(configs int, prefix bool) (linear.Result, error) {
		if configs == 0 {
			return linear.Result{Outcome: linear.Bounded, Reason: "configuration limit"}, nil
		}
		args := []string{strconv.Itoa(configs)}
		if prefix {
			args = append(args, "prefix")
		}
		var r linear.Result
		err := module.RunJSON(ctx, req.Timeout, req.History, &r, args...)
		if errors.Is(err, context.DeadlineExceeded) {
			report.WorkIncomplete = true
			return linear.Result{Outcome: linear.Bounded, Reason: "execution timeout"}, nil
		}
		if err != nil {
			return linear.Result{}, err
		}
		if r.Work < 0 || r.Work > configs {
			return linear.Result{}, errors.New("invalid linearization work count")
		}
		switch r.Outcome {
		case linear.Linearizable, linear.NonLinearizable, linear.Bounded, linear.Unknown, linear.Unsupported, linear.Invalid:
		default:
			return linear.Result{}, errors.New("invalid linearization outcome")
		}
		return r, nil
	}
	report.Result, err = run(req.Configs, false)
	if err != nil || report.Outcome != linear.NonLinearizable {
		return report, err
	}
	a := report.Assessment(report.Subject, report.Protocol, "apply")
	report.Failure = &a.Failure
	if req.Shrink == "prefix" {
		r, err := run(req.Configs-report.Work, true)
		report.Work += r.Work
		switch {
		case err == nil && r.Outcome == linear.NonLinearizable && r.Prefix != 0:
			report.PrefixOutcome, report.Prefix = r.Outcome, r.Prefix
		case err == nil && (r.Outcome == linear.Bounded || r.Outcome == linear.Unknown):
			report.PrefixOutcome, report.PrefixReason = r.Outcome, r.Reason
		default:
			report.PrefixOutcome, report.PrefixReason = linear.Unknown, "prefix search did not confirm the violation"
			report.WorkIncomplete = err != nil
		}
	}
	return report, nil
}
