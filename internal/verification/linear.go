package verification

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
	CheckCore          []byte // original evidence.json, nil for a fresh run
	LinearOptions
}

type LinearReport struct {
	linear.Result
	LinearOptions
	Artifact       string               `json:"artifact"`
	Scope          verify.Verdict       `json:"scope"`
	Tool           string               `json:"tool"`
	SourceDigest   string               `json:"model_sha256"`
	Subject        string               `json:"subject_sha256"`
	Protocol       string               `json:"protocol_sha256"`
	HistoryDigest  string               `json:"history_sha256"`
	Failure        *verify.FailureID    `json:"failure,omitempty"`
	PrefixOutcome  linear.Outcome       `json:"prefix_outcome,omitempty"`
	PrefixReason   string               `json:"prefix_reason,omitempty"`
	WorkIncomplete bool                 `json:"work_incomplete,omitempty"`
	Core           *linear.CoreEvidence `json:"core,omitempty"`
	CoreDigest     string               `json:"core_sha256,omitempty"`
	CoreChecked    bool                 `json:"core_checked,omitempty"`
}

// Bind the witness (including extraction work) to the exact observation
// separately from the subject and protocol shared by other histories.
func (r *LinearReport) bindConflict() ([]byte, error) {
	a := r.Assessment(r.Subject, r.Protocol, "apply")
	r.Failure = &a.Failure
	if r.Core == nil || !r.Core.Minimal {
		return nil, nil
	}
	data, err := json.Marshal(linear.Core{Result: r.Result, CoreEvidence: *r.Core})
	if err != nil {
		return nil, err
	}
	r.CoreDigest = contract.Fingerprint(r.Subject, r.Protocol, r.HistoryDigest, string(data))
	return data, nil
}

// Rebuild the canonical envelope using current inputs, not saved settings.
// This also rejects aliased numeric map keys such as "1" and "01".
func (r *LinearReport) loadCore(data []byte) ([]byte, error) {
	var saved LinearReport
	if contract.DecodeStrict(data, &saved) != nil || saved.Core == nil || !saved.Core.Minimal || saved.Work <= 0 || saved.Work > r.Configs {
		return nil, errors.New("expected complete conflict core evidence")
	}
	r.Result = linear.Result{Outcome: linear.NonLinearizable, Work: saved.Work}
	r.Core = saved.Core
	payload, err := r.bindConflict()
	if err != nil {
		return nil, err
	}
	canonical, err := json.Marshal(r)
	if err != nil || !bytes.Equal(data, append(canonical, '\n')) {
		return nil, errors.New("stale or altered conflict core evidence; expected the same model, history and limits")
	}
	return payload, nil
}

func Linearize(ctx context.Context, req LinearRequest) (LinearReport, error) {
	var report LinearReport
	if req.Configs <= 0 || req.Timeout <= 0 || req.Shrink != "" && req.Shrink != "prefix" && req.Shrink != "core" {
		return report, errors.New("expected positive configs and timeout, optional --shrink prefix or core")
	}
	if req.CheckCore != nil && req.Shrink != "core" {
		return report, errors.New("core evidence requires the core protocol")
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
		if req.CheckCore != nil {
			return report, errors.New(reason)
		}
		report.Result = linear.Result{Outcome: linear.Invalid, Reason: reason}
		return report, nil
	}
	var payload []byte
	if req.CheckCore != nil {
		payload, err = report.loadCore(req.CheckCore)
		if err != nil {
			return report, err
		}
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
	if req.CheckCore != nil {
		// The same hard subprocess deadline covers both conflict searches
		// and every necessity replay, even a nonterminating model callback.
		var checked struct {
			Checked bool
			Reason  string
		}
		input := bytes.Join([][]byte{req.History, payload}, []byte{'\n'})
		err := module.RunJSON(ctx, req.Timeout, input, &checked, strconv.Itoa(req.Configs), "check-core")
		if err != nil {
			return report, fmt.Errorf("core validation: %w", err)
		}
		if !checked.Checked {
			return report, fmt.Errorf("core validation failed: %s", checked.Reason)
		}
		report.CoreChecked = true
		return report, nil
	}
	run := func(configs int, mode string) (linear.Result, error) {
		if configs == 0 {
			return linear.Result{Outcome: linear.Bounded, Reason: "configuration limit"}, nil
		}
		args := []string{strconv.Itoa(configs)}
		if mode != "" {
			args = append(args, mode)
		}
		var r struct {
			linear.Result
			Evidence *linear.CoreEvidence
		}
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
		if mode == "core" && r.Outcome == linear.NonLinearizable {
			if r.Evidence == nil {
				return linear.Result{}, errors.New("missing conflict core result")
			}
			report.Core = r.Evidence
		}
		return r.Result, nil
	}
	mode := ""
	if req.Shrink == "core" {
		mode = "core"
	}
	report.Result, err = run(req.Configs, mode)
	if err != nil || report.Outcome != linear.NonLinearizable {
		return report, err
	}
	if _, err := report.bindConflict(); err != nil {
		return report, err
	}
	if req.Shrink == "prefix" {
		r, err := run(req.Configs-report.Work, "prefix")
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
