package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/reoring/go4t/internal/symbolic"
	"github.com/reoring/go4t/verify"
	v "github.com/reoring/go4t/verify/symbolic"
)

type symbolicOptions struct {
	request          symbolic.Request
	enabled          bool
	check, discovery string
}

func (o *symbolicOptions) register(f *flag.FlagSet) {
	r := &o.request
	r.Limits = v.DefaultLimits()
	f.Func("engine", "cegar: synthesize an inductive proof", func(s string) error {
		if s != "cegar" || o.enabled {
			return errors.New("expected --engine cegar once")
		}
		o.enabled = true
		return nil
	})
	f.StringVar(&r.Backend, "backend", "native", "symbolic discovery: native or hybrid")
	f.Func("predicate", "additional state distinction (repeatable)", func(s string) error {
		if !validName(s) || slices.Contains(r.Predicates, s) {
			return errors.New("expected distinct predicate names")
		}
		r.Predicates = append(r.Predicates, s)
		return nil
	})
	f.StringVar(&r.Allowed, "allowed", "", "input permission function")
	f.BoolVar(&r.RequireSimulation, "require-simulation", false, "require both simulation and independent induction")
	f.StringVar(&o.check, "check", "", "recheck a symbolic proof against this model")
	f.StringVar(&o.discovery, "emit-discovery", "", "new directory for search diagnostics")
	l := &r.Limits
	f.IntVar(&l.Edges, "edges", l.Edges, "cumulative abstract edges")
	f.IntVar(&l.Predicates, "predicates-limit", l.Predicates, "active predicates including bad")
	f.IntVar(&l.Candidates, "candidate-limit", l.Candidates, "proposed distinctions")
	f.IntVar(&l.Refinements, "refinements", l.Refinements, "refinement rounds")
	f.IntVar(&l.Steps, "replay-steps", l.Steps, "concrete steps including confirmation")
	f.IntVar(&l.Queries, "smt-queries", l.Queries, "solver queries")
	f.IntVar(&l.Proofs, "proof-limit", l.Proofs, "proof attempts")
}

func (o symbolicOptions) validate(f *flag.FlagSet) error {
	var err error
	f.Visit(func(x *flag.Flag) {
		if err != nil {
			return
		}
		switch x.Name {
		case "engine", "states", "timeout", "invariant":
			return
		case "emit-proof":
			if o.enabled && (x.Value.String() == "" || o.check != "") {
				err = errors.New("--emit-proof needs a new path and cannot be combined with --check")
			}
			return
		case "candidate", "strengthen", "pairs", "composition", "population":
			if o.enabled {
				err = fmt.Errorf("--%s cannot be combined with --engine cegar", x.Name)
			}
			return
		}
		if !o.enabled {
			err = fmt.Errorf("--%s requires --engine cegar", x.Name)
			return
		}
		if (x.Name != "predicate" && x.Value.String() == "") || (x.Name == "allowed" && !validName(o.request.Allowed)) {
			err = fmt.Errorf("invalid --%s value", x.Name)
			return
		}
		if o.check != "" {
			switch x.Name {
			case "check", "allowed", "require-simulation", "edges", "predicates-limit", "proof-limit":
			default:
				err = fmt.Errorf("--%s is a discovery option, not valid with --check", x.Name)
			}
		}
	})
	return err
}

func (o symbolicOptions) run(input, out string) error {
	for _, dir := range []string{out, o.discovery} {
		if dir != "" {
			if err := reviewDestination("prove", input, dir); err != nil {
				return err
			}
		}
	}
	if out != "" && o.discovery != "" {
		// One new directory must not turn the other into an existing one.
		for _, pair := range [][2]string{{out, o.discovery}, {o.discovery, out}} {
			from, err := filepath.Abs(pair[0])
			if err != nil {
				return err
			}
			to, err := filepath.Abs(pair[1])
			if err != nil {
				return err
			}
			if rel, err := filepath.Rel(from, to); err == nil && filepath.IsLocal(rel) {
				return errors.New("prove: separate proof and discovery directories required")
			}
		}
	}
	var err error
	req := o.request
	req.Files, err = modelFiles(input)
	if err != nil {
		return err
	}
	req.Tool, err = bindingBinaryIdentity()
	if err != nil {
		return err
	}
	var report symbolic.Report
	if o.check != "" {
		report, err = readSymbolicReview(req, o.check)
	} else {
		report, err = symbolic.Prove(context.Background(), req)
	}
	if err != nil {
		return diagnostic(input, err)
	}
	if err := recheckModel(input, req.Files); err != nil {
		return err
	}
	if o.discovery != "" && report.Subject != "" {
		if err := writeDiscovery(o.discovery, report, func() error { return recheckModel(input, req.Files) }); err != nil {
			return err
		}
	}
	return emitProof(input, out, req.Files, report, report.Verdict, report.Reason, report.ProofFile, report.Proof.Source)
}

// Never pass the review directory to a compiler. Only an exact copy of the
// selected source files, the one checked proof and its manifest are allowed.
func readSymbolicReview(req symbolic.Request, dir string) (symbolic.Report, error) {
	var saved symbolic.Report
	info, err := os.Lstat(filepath.Clean(dir))
	if err != nil || !info.IsDir() {
		return saved, errors.New("expected a symbolic review directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return saved, err
	}
	if len(entries) != len(req.Files)+2 {
		return saved, errors.New("incomplete or extended symbolic review")
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<20 {
			return saved, fmt.Errorf("invalid review file %q", entry.Name())
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "evidence.json"))
	if err != nil {
		return saved, err
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		return saved, err
	}
	canonical, err := json.Marshal(saved)
	if err != nil || !bytes.Equal(data, append(canonical, '\n')) {
		return saved, errors.New("noncanonical or incomplete symbolic evidence")
	}
	if saved.ProofFile == "" || !filepath.IsLocal(saved.ProofFile) || filepath.Base(saved.ProofFile) != saved.ProofFile || filepath.Ext(saved.ProofFile) != ".gt" || req.Files[saved.ProofFile] != nil {
		return saved, errors.New("invalid symbolic proof name")
	}
	for name, want := range req.Files {
		actual, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(actual, want) {
			return saved, fmt.Errorf("review differs from original %s", name)
		}
	}
	proof, err := os.ReadFile(filepath.Join(dir, saved.ProofFile))
	if err != nil {
		return saved, err
	}
	return symbolic.Recheck(context.Background(), req, saved, proof)
}

func writeDiscovery(dir string, r symbolic.Report, recheck func() error) error {
	d := r.Discovery
	files := make(map[string][]byte)
	for name, value := range map[string]any{
		"predicates": d.Predicates, "relation": d.Graph, "refinements": d.Refinements,
		"counterexamples": struct {
			Abstract *v.Trace  `json:"abstract,omitempty"`
			Concrete *[]string `json:"concrete,omitempty"`
		}{d.Trace, r.Events},
		"region": r.Proof.Region, "metrics": struct {
			Subject string         `json:"subject_sha256"`
			Backend string         `json:"backend"`
			Verdict verify.Verdict `json:"verdict"`
			Work    v.Work         `json:"work"`
		}{r.Subject, d.Backend, r.Verdict, d.Work},
	} {
		b, err := json.Marshal(value)
		if err != nil {
			return err
		}
		files[name+".json"] = append(b, '\n')
	}
	return publishReview("prove", dir, files, recheck)
}
