package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
)

func runCampaign(f *flag.FlagSet, args []string) error {
	var req verification.CampaignRequest
	f.StringVar(&req.Campaign, "campaign", "", "declared set of checks")
	f.StringVar(&req.Property, "property", "", "declared Bool predicate")
	f.StringVar(&req.Guide, "guide", "", "declared feedback plan or coverage")
	f.StringVar(&req.Policy, "harvest", "", "all or first failing input")
	f.IntVar(&req.MaxFindings, "max-findings", 32, "maximum distinct confirmed failure IDs")
	f.IntVar(&req.RequestedTrials, "trials", 100, "additional generated inputs")
	f.Int64Var(&req.Seed, "seed", 0x674f3474, "signed generator seed")
	f.DurationVar(&req.Timeout, "timeout", 30*time.Second, "execution timeout")
	shrink := f.Bool("shrink", false, "reduce confirmed witnesses")
	regressions := f.String("regressions", "", "replay representatives from a campaign report")
	corpus := f.String("corpus", "", "remeasure exploration inputs from a campaign report")
	output := f.String("emit-report", "", "new directory for the campaign report")
	f.VisitAll(func(v *flag.Flag) { v.Value = &propertyFlag{Value: v.Value} })
	if err := f.Parse(args); err != nil {
		return fmt.Errorf("test: %w", err)
	}
	var invalid string
	f.Visit(func(v *flag.Flag) {
		if strings.TrimSpace(v.Value.String()) == "" {
			invalid = v.Name
		}
	})
	switch {
	case invalid != "":
		return fmt.Errorf("test: empty --%s", invalid)
	case f.NArg() != 1:
		return errors.New("test: expected one campaign model")
	case *corpus != "" && req.Guide == "":
		return errors.New("test: --corpus requires --guide")
	}
	if req.Policy == "" {
		req.Policy = "all"
		if req.Property != "" {
			req.Policy = "first"
		}
	}
	if *shrink {
		req.ShrinkWork = verification.PropertyShrinkBudget
	}
	if err := req.Validate(); err != nil {
		return fmt.Errorf("test: %w", err)
	}
	input := f.Arg(0)
	if *output != "" {
		if err := reviewDestination("test", input, *output); err != nil {
			return err
		}
	}
	var imports campaignSources
	var err error
	if req.Regressions, err = imports.load(*regressions, *output); err != nil {
		return err
	}
	if req.Corpus, err = imports.load(*corpus, *output); err != nil {
		return err
	}
	files, err := parseFiles([]string{input})
	if err != nil {
		return err
	}
	req.SourceDigest, err = modelDigest(files)
	if err != nil {
		return err
	}
	req.Program, err = checkFiles(files, false)
	if err != nil {
		return err
	}
	req.Tool, err = bindingBinaryIdentity()
	if err != nil {
		return err
	}
	r, err := verification.CheckCampaign(context.Background(), req)
	if err != nil {
		return fmt.Errorf("test: campaign: %w", err)
	}
	data, err := campaignJSON(r)
	if err != nil {
		return err
	}
	recheck := func() error {
		current, err := parseFiles([]string{input})
		if err != nil {
			return err
		}
		if after, err := modelDigest(current); err != nil || after != req.SourceDigest {
			return errors.New("test: campaign model changed during execution")
		}
		for _, source := range imports {
			if after, err := readCampaignFile(source.dir); err != nil || !bytes.Equal(after, source.original) {
				return fmt.Errorf("test: campaign report %q changed during execution", source.dir)
			}
		}
		return nil
	}
	if *output != "" && (r.Verdict == verify.Tested || r.Verdict == verify.Counterexample) {
		if err := publishReview("test", *output, map[string][]byte{"report.json": data}, recheck); err != nil {
			return err
		}
	} else if err := recheck(); err != nil {
		return err
	}
	if _, err := os.Stdout.Write(data); err != nil {
		return err
	}
	if r.Verdict != verify.Tested {
		return exitStatus(1)
	}
	return nil
}

type campaignEvidence struct {
	verification.CampaignReport
	Digest string `json:"report_sha256"`
}

func campaignJSON(r verification.CampaignReport) ([]byte, error) {
	body, err := abstractJSON(r)
	if err != nil {
		return nil, err
	}
	data, err := abstractJSON(campaignEvidence{CampaignReport: r, Digest: abstractSHA(body)})
	if len(data) > verification.MaxCampaignReport {
		return nil, errors.New("test: campaign report exceeds 8 MiB")
	}
	return data, err
}

type campaignSource struct {
	dir      string
	original []byte
	report   verification.CampaignReport
}

// Both channels may refer to the same report. Pin and decode it only once.
type campaignSources []*campaignSource

func (sources *campaignSources) load(dir, output string) (*verification.CampaignReport, error) {
	if dir == "" {
		return nil, nil
	}
	dir = filepath.Clean(dir)
	for _, source := range *sources {
		if source.dir == dir {
			return &source.report, nil
		}
	}
	data, err := readCampaignFile(dir)
	if err != nil {
		return nil, err
	}
	if output != "" {
		if err := reviewDestination("test", dir, output); err != nil {
			return nil, err
		}
	}
	var saved campaignEvidence
	if err := contract.DecodeStrict(data, &saved); err != nil {
		return nil, fmt.Errorf("test: invalid campaign report: %w", err)
	}
	canonical, err := campaignJSON(saved.CampaignReport)
	if err != nil || !bytes.Equal(canonical, data) {
		return nil, fmt.Errorf("test: %w: incomplete or altered campaign report", decision.ErrDrift)
	}
	source := &campaignSource{dir, data, saved.CampaignReport}
	*sources = append(*sources, source)
	return &source.report, nil
}

func readCampaignFile(dir string) ([]byte, error) {
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return nil, errors.New("test: expected a campaign report directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "report.json" {
		return nil, errors.New("test: expected only report.json in campaign report directory")
	}
	info, err := entries[0].Info()
	if err != nil || !info.Mode().IsRegular() || info.Size() > verification.MaxCampaignReport {
		return nil, errors.New("test: expected a regular report.json of at most 8 MiB")
	}
	f, err := os.Open(filepath.Join(dir, "report.json"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, verification.MaxCampaignReport+1))
	if len(data) > verification.MaxCampaignReport {
		return nil, errors.New("test: campaign report exceeds 8 MiB")
	}
	return data, err
}
