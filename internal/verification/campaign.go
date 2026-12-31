package verification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/property"
)

const (
	campaignArtifact    = "go4t-campaign-v1"
	campaignCorpusLimit = 64
	maxCampaignFindings = 256
	MaxCampaignReport   = 8 << 20
)

type CampaignOptions struct {
	Campaign        string        `json:"campaign,omitempty"`
	Property        string        `json:"property,omitempty"`
	Guide           string        `json:"guide,omitempty"`
	Policy          string        `json:"harvest"`
	Seed            int64         `json:"seed"`
	RequestedTrials int           `json:"requested_trials"`
	MaxFindings     int           `json:"max_findings"`
	ShrinkWork      int           `json:"shrink_work"`
	Timeout         time.Duration `json:"timeout"`
}

func (o CampaignOptions) Validate() error {
	switch {
	case (o.Campaign == "") == (o.Property == "") || o.Campaign != "" && !campaignName(o.Campaign) || o.Property != "" && !campaignName(o.Property):
		return errors.New("expected exactly one --campaign NAME or --property NAME")
	case o.Property != "" && o.Guide == "" || o.Guide != "" && !campaignName(o.Guide):
		return errors.New("expected --guide NAME or --guide coverage")
	case o.Policy != "all" && o.Policy != "first":
		return errors.New("expected --harvest all or first")
	case o.MaxFindings < 1 || o.MaxFindings > maxCampaignFindings:
		return fmt.Errorf("expected --max-findings in 1..%d", maxCampaignFindings)
	case o.RequestedTrials < 1 || o.RequestedTrials > MaxPropertyTrials || o.Timeout <= 0:
		return fmt.Errorf("expected --trials in 1..%d and a positive --timeout", MaxPropertyTrials)
	case o.ShrinkWork != 0 && o.ShrinkWork != PropertyShrinkBudget:
		return errors.New("invalid campaign shrink budget")
	}
	return nil
}

type CampaignRequest struct {
	CampaignOptions
	Program             *types.Program
	SourceDigest, Tool  string
	Regressions, Corpus *CampaignReport
}

type CampaignReport struct {
	property.CampaignResult
	CampaignOptions
	Artifact     string   `json:"artifact"`
	Checks       []string `json:"checks"`
	Precondition string   `json:"precondition,omitempty"`
	Tool         string   `json:"tool"`
	SourceDigest string   `json:"model_sha256"`
	Subject      string   `json:"subject_sha256"`
	Protocol     string   `json:"protocol_sha256"`
	ConfirmWork  int      `json:"confirm_work"`
	CorpusLimit  int      `json:"corpus_limit"`
	Regressions  int      `json:"regressions"`
	Imported     int      `json:"imported"`
	Fresh        int      `json:"fresh"`
}

type campaignImport struct {
	Result              property.CampaignResult
	Regressions, Corpus bool
}

func (r CampaignReport) imports(req CampaignRequest) ([]campaignImport, error) {
	var imports []campaignImport
	for _, old := range []*CampaignReport{req.Regressions, req.Corpus} {
		if old == nil || len(imports) != 0 && req.Regressions == req.Corpus {
			continue
		}
		if old.Artifact != r.Artifact || old.Tool != r.Tool || old.SourceDigest != r.SourceDigest || old.Subject != r.Subject || old.Protocol != r.Protocol ||
			old.Campaign != r.Campaign || old.Property != r.Property || old.Guide != r.Guide || old.Precondition != r.Precondition || !slices.Equal(old.Checks, r.Checks) {
			return nil, fmt.Errorf("%w: stale campaign report; expected original model, tool, checks and guide", decision.ErrDrift)
		}
		if err := old.validate(); err != nil {
			return nil, fmt.Errorf("%w: invalid campaign report: %v", decision.ErrDrift, err)
		}
		if old.Verdict != verify.Tested && old.Verdict != verify.Counterexample {
			return nil, fmt.Errorf("%w: incomplete campaign report", decision.ErrDrift)
		}
		if old == req.Regressions && len(old.Findings) == 0 {
			return nil, errors.New("--regressions requires confirmed campaign findings")
		}
		if old == req.Corpus && len(old.Corpus) == 0 {
			return nil, errors.New("--corpus requires retained exploration inputs")
		}
		imports = append(imports, campaignImport{Result: old.CampaignResult, Regressions: old == req.Regressions, Corpus: old == req.Corpus})
	}
	return imports, nil
}

func CheckCampaign(ctx context.Context, req CampaignRequest) (CampaignReport, error) {
	r := CampaignReport{CampaignOptions: req.CampaignOptions, Artifact: campaignArtifact, SourceDigest: req.SourceDigest, Tool: req.Tool}
	if err := req.Validate(); err != nil {
		return r, err
	}
	plan, err := resolveCampaign(req.Program, req.CampaignOptions)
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
	r.Checks, r.Precondition = plan.checks, plan.guard
	r.Subject = contract.Fingerprint(campaignArtifact, req.Tool, req.SourceDigest, string(env))
	// The model pins the definitions and the protocol pins their roles. A new
	// search can choose different bounds or a seed without changing a trial.
	r.Protocol = contract.Fingerprint(append([]string{campaignArtifact, r.Campaign, r.Property, r.Guide, plan.guard}, plan.checks...)...)
	// At most one confirmation per newly measured identity and per probe.
	r.ConfirmWork = r.MaxFindings + r.ShrinkWork
	if req.Guide != "" {
		r.CorpusLimit = campaignCorpusLimit
	}
	imports, err := r.imports(req)
	if err != nil {
		return r, err
	}
	pkg, err := generate(module, req.Program)
	if err != nil {
		return r, err
	}
	source, err := campaignDriver(pkg, plan)
	if err != nil {
		return r, err
	}
	if err := module.Build(ctx, source); err != nil {
		return r, err
	}
	return r.execute(ctx, module, imports)
}

func (r CampaignReport) execute(ctx context.Context, module *driver.Module, imports []campaignImport) (CampaignReport, error) {
	opts := property.SweepOptions{
		Subject: r.Subject, Protocol: r.Protocol, Seed: r.Seed, Trials: r.RequestedTrials,
		MaxFindings: r.MaxFindings, ShrinkWork: r.ShrinkWork, ConfirmWork: r.ConfirmWork,
		FirstFailure: r.Policy == "first", CorpusLimit: r.CorpusLimit,
	}
	// Leave time for the cooperative cutoff to return confirmed findings.
	// RunJSON's hard wall still bounds a non-returning model predicate.
	deadline := time.Now().Add(r.Timeout - min(r.Timeout/10, 250*time.Millisecond))
	input, err := json.Marshal(struct {
		Options  property.SweepOptions
		Imports  []campaignImport
		Deadline time.Time
		Limit    int
	}{opts, imports, deadline, MaxCampaignReport})
	if err != nil {
		return r, err
	}
	var reply struct {
		Result      property.CampaignResult
		Regressions int
		Error       string
	}
	if err := module.RunJSON(ctx, r.Timeout, input, &reply); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			r.Verdict, r.Completion = verify.Bounded, "CANCELED"
			return r, nil
		}
		return r, err
	}
	if reply.Error != "" {
		return r, errors.New(reply.Error)
	}
	r.CampaignResult = reply.Result
	r.Regressions = min(reply.Regressions, r.Trials)
	for _, old := range imports {
		if old.Corpus {
			r.Imported = min(len(old.Result.Corpus), r.Trials-r.Regressions)
		}
	}
	r.Fresh = r.Trials - r.Regressions - r.Imported
	return r, r.validate()
}
