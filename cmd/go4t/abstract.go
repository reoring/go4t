package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify"
	a "github.com/reoring/go4t/verify/abstraction"
)

func abstractLimits() a.Limits {
	return a.Limits{States: 100000, Depth: -1, Edges: 2000000, Timeout: 30 * time.Second, Certificate: 20000000, Predicates: 4096, LiftSteps: 2000000}
}

func runAbstract(flags *flag.FlagSet, args []string) error {
	var p a.Plan
	limits := abstractLimits()
	flags.IntVar(&limits.States, "states", limits.States, "reachable detail states")
	flags.IntVar(&limits.Depth, "depth", limits.Depth, "shortest discovery path")
	flags.IntVar(&limits.Edges, "edges", limits.Edges, "allowed detail edges")
	flags.DurationVar(&limits.Timeout, "timeout", limits.Timeout, "engine time budget")
	flags.IntVar(&limits.Certificate, "certificate-limit", limits.Certificate, "state/test cells")
	flags.IntVar(&limits.Predicates, "predicate-limit", limits.Predicates, "diagnostic candidates")
	flags.IntVar(&limits.LiftSteps, "lift-steps", limits.LiftSteps, "steps to restore a loop")
	for _, item := range []struct {
		key string
		dst *string
	}{
		{"plan", &p.Name}, {"preserve-conformance", &p.Conformance}, {"preserve-progress", &p.Progress},
	} {
		flags.Func(item.key, "named preservation selector", func(value string) error {
			if *item.dst != "" || !validName(value) {
				return errors.New("expected one valid selector")
			}
			*item.dst = value
			return nil
		})
	}
	flags.Func("preserve-invariant", "named safety predicate (repeatable)", func(name string) error {
		if !validName(name) || slices.Contains(p.Invariants, name) {
			return errors.New("expected distinct invariant names")
		}
		p.Invariants = append(p.Invariants, name)
		return nil
	})
	flags.Func("predicates", "auto: explain distinctions using symbolic fields", func(v string) error {
		if p.Auto || v != "auto" {
			return errors.New("expected --predicates auto once")
		}
		p.Auto = true
		return nil
	})
	safety := flags.Bool("check-safety", false, "also require all preserved invariants to hold")
	output := flags.String("emit-model", "", "publish a checked abstraction in a new directory")
	projection := flags.Bool("emit-projection", false, "also emit a checked reachable BFS ID projection")
	check := flags.String("check", "", "revalidate a review against this source")
	pin := flags.String("pin", "", "trusted SHA-256 of evidence.json")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("abstract: %w", err)
	}
	if flags.NArg() != 1 || *output != "" && *check != "" || *pin != "" && *check == "" || *projection && *output == "" {
		return errors.New(usage)
	}
	var invalidFlag string
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "pin" && *pin == "" || f.Name == "check" && *check == "" || f.Name == "emit-model" && *output == "" {
			invalidFlag = f.Name
		}
	})
	if invalidFlag != "" {
		return fmt.Errorf("abstract: missing --%s value", invalidFlag)
	}
	if limits.States < 0 || limits.Depth < -1 || limits.Edges < 0 || limits.Timeout <= 0 || limits.Certificate < 0 || limits.Predicates < 0 || limits.LiftSteps < 0 {
		return errors.New("abstract: invalid limits")
	}
	input := flags.Arg(0)
	if *output != "" {
		if err := reviewDestination("abstract", input, *output); err != nil {
			return err
		}
	}
	var review *abstractReview
	var err error
	direct := len(p.Invariants) > 0 || p.Progress != "" || p.Conformance != ""
	if *check != "" {
		review, err = loadAbstract(*check, *pin)
		if err != nil {
			return err
		}
		if review.manifest.Limits != limits {
			return errors.New("abstract: recheck requires the original limits")
		}
		if p.Name == "" && !direct && *pin != "" {
			p = review.selector()
			direct = p.Name == ""
		}
	}
	if (p.Name != "") == direct {
		return errors.New("abstract: specify either --plan or at least one --preserve-* selector")
	}
	files, err := parseFiles([]string{input})
	if err != nil {
		return err
	}
	digest, err := modelDigest(files)
	if err != nil {
		return err
	}
	program, err := checkFiles(files, false)
	if err != nil {
		return err
	}
	tool, err := bindingBinaryIdentity()
	if err != nil {
		return err
	}
	req := verification.AbstractionRequest{Modules: files, Program: program, SourceDigest: digest, Tool: tool, Request: a.Request{Plan: p, Limits: limits}}
	if review != nil {
		req.Request.Check = &review.artifact
	}
	ctx := context.Background()
	r, err := verification.Abstraction(ctx, req)
	if err != nil {
		return err
	}
	recheck := func() error {
		current, err := parseFiles([]string{input})
		if err != nil {
			return err
		}
		if after, err := modelDigest(current); err != nil || after != digest {
			return errors.New("abstract: model changed during verification")
		}
		if review != nil {
			_, err = loadAbstract(*check, review.pin)
		}
		return err
	}
	var evidence string
	var safetyResult *verify.Report
	if r.Verdict == verify.Exhaustive {
		if r.Artifact == nil || r.Exactness != verify.Exhaustive || r.Minimality != verify.Exhaustive {
			return errors.New("abstract: missing checked quotient")
		}
		if *safety {
			if len(r.Artifact.Plan.Invariants) == 0 {
				return errors.New("abstract: --check-safety requires a preserved invariant")
			}
			safetyResult = abstractSafety(r.Artifact)
		}
		if *output != "" || review != nil {
			source, err := checkAbstractSource(ctx, r, review)
			if err != nil {
				return err
			}
			var mapping []byte
			if *projection || review != nil && review.manifest.Projection {
				mapping, err = verification.EmitProjection(ctx, r.Artifact.Certificate.ClassOf)
				if err != nil {
					return err
				}
				if review != nil && abstractSHA(mapping) != review.manifest.Digests["projection.gt"] {
					return errors.New("projection source differs from checked correspondence")
				}
			}
			if *output != "" {
				evidence, err = publishAbstract(*output, r, limits, source, mapping, recheck)
				if err != nil {
					return err
				}
			} else {
				evidence = review.pin
			}
		}
	}
	if *output == "" || r.Verdict != verify.Exhaustive {
		if err := recheck(); err != nil {
			return err
		}
	}
	r.Artifact = nil
	if err := json.NewEncoder(os.Stdout).Encode(struct {
		verification.AbstractionReport
		Pin    string         `json:"evidence_sha256,omitempty"`
		Safety *verify.Report `json:"safety,omitempty"`
	}{r, evidence, safetyResult}); err != nil {
		return err
	}
	if r.Verdict != verify.Exhaustive || safetyResult != nil && safetyResult.Verdict != verify.Exhaustive {
		return exitStatus(1)
	}
	return nil
}

// Each row is reachable and every safety bit was independently checked on
// every member. Class IDs are in first-discovery order, so a predecessor
// tree yields a shortest concrete input word even after quotienting.
func abstractSafety(art *a.Artifact) *verify.Report {
	g := art.Quotient
	type parent struct{ from, event int }
	parents := make([]parent, 1, len(g.Rows))
	for i, row := range g.Rows {
		if bit := slices.Index(row.Label.Safety, false); bit >= 0 {
			path := []string{}
			for at := i; at != 0; at = parents[at].from {
				path = append(path, g.Events[parents[at].event])
			}
			slices.Reverse(path)
			return &verify.Report{Verdict: verify.Counterexample, Reason: art.Plan.Invariants[bit], Checked: uint64(i + 1), Events: path}
		}
		for _, edge := range row.Edges {
			if edge.To == len(parents) {
				parents = append(parents, parent{i, edge.Event})
			}
		}
	}
	return &verify.Report{Verdict: verify.Exhaustive, Checked: uint64(len(g.Rows))}
}
