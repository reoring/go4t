package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/discovery"
	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/mutation"
)

type mutationPlan struct {
	Properties []string       `json:"properties"`
	Mutants    []mutationEdit `json:"mutants"`
}

type mutationEdit struct {
	Name   string   `json:"name"`
	From   string   `json:"from"`
	To     *string  `json:"to"` // an explicit empty replacement deletes text
	Expect []string `json:"expect"`
}

type mutationCheck struct {
	Property   string            `json:"property"`
	Assessment verify.Assessment `json:"assessment"`
	Report     *verify.Report    `json:"report,omitempty"`
	Error      string            `json:"error,omitempty"`
	Outcome    mutation.Outcome  `json:"outcome,omitempty"` // comparison, absent on the baseline
}

type mutationResult struct {
	Name            string                          `json:"name"`
	Expect          []string                        `json:"expect"`
	Outcome         mutation.Outcome                `json:"outcome"`
	Checks          []mutationCheck                 `json:"checks"`
	Error           string                          `json:"error,omitempty"`
	Diagnosis       *verification.MutationDiagnosis `json:"diagnosis,omitempty"`
	Suggestions     *discovery.Advice               `json:"suggestions,omitempty"`
	SuggestionError string                          `json:"suggestion_error,omitempty"`
}

type mutationReport struct {
	Tool        string               `json:"tool"`
	PlanSHA256  string               `json:"plan_sha256"`
	States      int                  `json:"states"`
	Depth       int                  `json:"depth"`
	Timeout     string               `json:"timeout"`
	CoverBudget int                  `json:"cover_budget"`
	Properties  []string             `json:"properties"`
	Baseline    []mutationCheck      `json:"baseline"`
	Results     []mutationResult     `json:"results"`
	Cells       [][]mutation.Outcome `json:"cells"`
	Cover       mutation.Cover       `json:"cover"`
	Passed      bool                 `json:"passed"`
}

func runMutate(f *flag.FlagSet, args []string) error {
	planFile := f.String("plan", "", "mutation plan JSON")
	out := f.String("emit-report", "", "new directory for report.json")
	suggest := f.Bool("suggest-laws", false, "look for lost laws on survivors")
	analyze := f.Bool("analyze-survivors", false, "diagnose a concrete paired trace without changing the gate")
	guide := f.Bool("guide-survivors", false, "guide paired probes toward a differing invariant read (implies --analyze-survivors)")
	budget := f.Int("cover-budget", 100000, "maximum property sets to consider")
	limits := verify.Limits{Depth: -1}
	f.IntVar(&limits.States, "states", 100000, "maximum visited states per search")
	f.DurationVar(&limits.Timeout, "timeout", 30*time.Second, "timeout per search")
	if err := f.Parse(args); err != nil {
		return fmt.Errorf("mutate: %w", err)
	}
	if f.NArg() != 1 || filepath.Ext(f.Arg(0)) != ".gt" || *planFile == "" {
		return errors.New("mutate: expected one FILE.gt and --plan FILE")
	}
	if limits.States <= 0 || limits.Timeout <= 0 || *budget < 0 {
		return errors.New("mutate: expected positive states and timeout and a nonnegative cover budget")
	}
	input := f.Arg(0)
	if *out != "" {
		if err := reviewDestination("mutate", input, *out); err != nil {
			return err
		}
	}
	data, err := os.ReadFile(*planFile)
	if err != nil {
		return err
	}
	var plan mutationPlan
	if err := contract.DecodeStrict(data, &plan); err != nil {
		return fmt.Errorf("mutate: plan: %w", err)
	}
	if err := plan.validate(); err != nil {
		return fmt.Errorf("mutate: plan: %w", err)
	}
	src, err := os.ReadFile(input)
	if err != nil {
		return err
	}
	tool, err := bindingBinaryIdentity()
	if err != nil {
		return err
	}
	name := filepath.Base(input)
	base, err := loadMutationModel(name, string(src), tool, plan.Properties, nil)
	if err != nil {
		return fmt.Errorf("mutate: baseline: %w", err)
	}
	ctx := context.Background()
	r := mutationReport{Tool: tool, PlanSHA256: fmt.Sprintf("%x", sha256.Sum256(data)), Properties: plan.Properties,
		States: limits.States, Depth: limits.Depth, Timeout: limits.Timeout.String(), CoverBudget: *budget, Passed: true}
	scope := mutationScope{baseline: base.subject, plan: r.PlanSHA256, limits: limits, guide: *guide}
	r.Baseline = scope.explore(ctx, base, plan.Properties)
	for range plan.Properties {
		r.Cells = append(r.Cells, make([]mutation.Outcome, len(plan.Mutants)))
	}
	files := map[string][]byte{name: src}
	var advisor discovery.Advisor
	names := make([]string, len(plan.Mutants))
	for j, edit := range plan.Mutants {
		names[j] = edit.Name
		result, variant := edit.compare(ctx, base, r.Baseline, scope, tool)
		for i, check := range result.Checks {
			r.Cells[i][j] = check.Outcome
		}
		if *analyze || *guide {
			result.Diagnosis = edit.diagnose(ctx, base, variant, result, scope)
		}
		if *suggest && result.Outcome == mutation.Survived && (result.Diagnosis == nil || result.Diagnosis.Status == mutation.MissingProperty) {
			search, cancel := context.WithTimeout(ctx, limits.Timeout)
			advice, err := advisor.Suggest(search, files, map[string][]byte{name: []byte(variant.source)}, tool)
			cancel()
			if err != nil {
				result.SuggestionError = err.Error()
			} else {
				result.Suggestions = &advice
			}
		}
		r.Results = append(r.Results, result)
		r.Passed = r.Passed && result.Outcome == mutation.Caught
	}
	r.Cover, err = mutation.Coverage(r.Properties, names, r.Cells, *budget)
	if err != nil {
		return err
	}
	recheck := func() error {
		if err := recheckModel(input, files); err != nil {
			return err
		}
		current, err := os.ReadFile(*planFile)
		if err != nil {
			return err
		}
		if !bytes.Equal(data, current) {
			return errors.New("mutate: plan changed during verification")
		}
		return nil
	}
	encoded, err := json.Marshal(r)
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	if *out != "" {
		err = publishReview("mutate", *out, map[string][]byte{"report.json": encoded}, recheck)
	} else {
		err = recheck()
	}
	if err != nil {
		return err
	}
	if _, err := os.Stdout.Write(encoded); err != nil {
		return err
	}
	if !r.Passed {
		return exitStatus(1)
	}
	return nil
}

func (p mutationPlan) validate() error {
	if len(p.Properties) == 0 || len(p.Mutants) == 0 {
		return errors.New("expected nonempty properties and mutants")
	}
	properties := make(map[string]bool, len(p.Properties))
	for _, s := range p.Properties {
		if !validName(s) || strings.HasPrefix(s, "_") || properties[s] {
			return fmt.Errorf("invalid or duplicate property %q", s)
		}
		properties[s] = true
	}
	names := make(map[string]bool, len(p.Mutants))
	for _, m := range p.Mutants {
		if strings.TrimSpace(m.Name) == "" || names[m.Name] {
			return fmt.Errorf("blank or duplicate mutant name %q", m.Name)
		}
		names[m.Name] = true
		if strings.TrimSpace(m.From) == "" || m.To == nil || len(m.Expect) == 0 {
			return fmt.Errorf("%q requires from, to and nonempty expect", m.Name)
		}
		seen := make(map[string]bool, len(m.Expect))
		for _, s := range m.Expect {
			if !properties[s] || seen[s] {
				return fmt.Errorf("%q: unknown or duplicate expected property %q", m.Name, s)
			}
			seen[s] = true
		}
	}
	return nil
}

type mutationModel struct {
	name, source  string
	before, after string // immutable source, including both braces of step
	program       *types.Program
	subject       string
}

// Parser columns count runes; the exact replacement and source pins use bytes.
func mutationOffset(src string, pos ast.Pos) int {
	i := 0
	for line := 1; line < pos.Line; line++ {
		i += strings.IndexByte(src[i:], '\n') + 1
	}
	for col := 1; col < pos.Col; col++ {
		_, size := utf8.DecodeRuneInString(src[i:])
		i += size
	}
	return i
}

func loadMutationModel(name, src, tool string, properties []string, base *mutationModel) (mutationModel, error) {
	m := mutationModel{name: name, source: src, subject: contract.Fingerprint("go4t-mutate-source-v1", tool, name, src)}
	file, err := parser.Parse(src)
	if err != nil {
		return m, err
	}
	file.Name = name
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if fn.Extern != nil {
			return m, fmt.Errorf("extern %q is not allowed", fn.Name)
		}
		if fn.Name == "step" {
			m.before = src[:mutationOffset(src, fn.Body.Pos)+1]
			m.after = src[mutationOffset(src, fn.Body.End)-1:]
		}
	}
	if m.before == "" {
		return m, errors.New("missing step body")
	}
	// A replacement can close the body early, add declarations or swallow a
	// suffix. Compare the new parser boundaries before loading anything.
	if base != nil && (m.before != base.before || m.after != base.after) {
		return m, errors.New("replacement changed source outside the step body")
	}
	mods, err := modules.LoadStandalone(file)
	if err != nil {
		return m, err
	}
	p, err := types.Check(mods)
	if err != nil {
		return m, err
	}
	entry := make(map[string]string)
	for id, fn := range p.Funcs {
		if p.Owners[id] == file.Package && fn.Constant == nil && len(fn.Scheme.TParams) == 0 && len(fn.Scheme.Constraints) == 0 {
			entry[p.ModuleNames[id]] = id
		}
	}
	step, initial := entry["step"], entry["initial"]
	if step == "" || initial == "" || len(p.Funcs[initial].Scheme.Type.Params) != 0 || len(p.Funcs[step].Scheme.Type.Params) != 2 {
		return m, errors.New("expected monomorphic initial() State and step(State, Event) State")
	}
	if base == nil {
		roots := []string{initial}
		for _, property := range properties {
			id := entry[property]
			if id == "" || len(p.Funcs[id].Scheme.Type.Params) != 1 || types.Unalias(p.Funcs[id].Scheme.Type.Ret) != types.Bool {
				return m, fmt.Errorf("expected invariant %s(State) Bool", property)
			}
			roots = append(roots, id)
		}
		// The fixed oracle must resolve even without step. Use the ordinary
		// transitive dependency check, including helpers and class methods.
		oracle := *p
		oracle.Funcs = maps.Clone(p.Funcs)
		delete(oracle.Funcs, step)
		if err := laws.CheckModelDependencies(&oracle, roots); err != nil {
			return m, fmt.Errorf("initial and invariants must be pure and independent of step: %w", err)
		}
	}
	if err := laws.CheckModelDependencies(p, []string{step}); err != nil {
		return m, fmt.Errorf("step: %w", err)
	}
	m.program = p
	return m, nil
}

type mutationScope struct {
	baseline, plan string
	limits         verify.Limits
	guide          bool
}

func (s mutationScope) explore(ctx context.Context, m mutationModel, properties []string) []mutationCheck {
	reports, err := verification.ExploreProperties(ctx, m.program, properties, s.limits)
	checks := make([]mutationCheck, len(properties))
	for i, property := range properties {
		protocol := contract.Fingerprint("go4t-mutate-safety-v1", s.baseline, s.plan, property,
			strconv.Itoa(s.limits.States), strconv.Itoa(s.limits.Depth), s.limits.Timeout.String())
		check := &checks[i]
		check.Property = property
		check.Assessment = verify.Assessment{Subject: m.subject, Protocol: protocol, Outcome: verify.Inconclusive}
		if err != nil {
			check.Error = err.Error()
			continue
		}
		check.Report = &reports[i]
		switch reports[i].Verdict {
		case verify.Exhaustive:
			check.Assessment.Outcome = verify.Passed
		case verify.Counterexample:
			check.Assessment.Outcome = verify.Failed
			check.Assessment.Failure = mutationFailure(property)
		}
	}
	return checks
}

func mutationFailure(property string) verify.FailureID {
	return verify.FailureID{Domain: "safety", Property: property, Kind: "INVARIANT_VIOLATED"}
}

func (edit mutationEdit) rewrite(base mutationModel, tool string) (mutationModel, error) {
	src := base.source
	i := strings.Index(src, edit.From)
	if i < 0 || i != strings.LastIndex(src, edit.From) {
		return mutationModel{}, errors.New("from must match exactly one site")
	}
	end := i + len(edit.From)
	if i < len(base.before) || end > len(src)-len(base.after) {
		return mutationModel{}, errors.New("replacement must be inside the step body")
	}
	if edit.From == *edit.To {
		return mutationModel{}, errors.New("replacement leaves the source unchanged")
	}
	return loadMutationModel(base.name, src[:i]+*edit.To+src[end:], tool, nil, &base)
}

func (edit mutationEdit) compare(ctx context.Context, base mutationModel, baseline []mutationCheck, scope mutationScope, tool string) (mutationResult, mutationModel) {
	trial := mutation.Mutation{Name: edit.Name, Baseline: base.subject}
	for _, property := range edit.Expect {
		trial.Expected = append(trial.Expected, mutationFailure(property))
	}
	result := mutationResult{Name: edit.Name, Expect: edit.Expect}
	variant, err := edit.rewrite(base, tool)
	trial.Variant = variant.subject
	stopped := verify.Inconclusive
	if err != nil {
		result.Error = err.Error()
		var d *types.Error
		if !errors.As(err, &d) || !laws.IsFuelFailure(d) {
			stopped = verify.Invalid
		}
	}
	// Expected violations are alternatives, not a demand that every property
	// fail. An incomplete comparison cannot certify detection or survival.
	priority := []mutation.Outcome{mutation.Survived, mutation.WrongFailure, mutation.Caught,
		mutation.Inconclusive, mutation.InvalidMutant, mutation.BaselineFailed}
	var checks []mutationCheck
	if err == nil {
		var properties []string
		for _, b := range baseline {
			if b.Assessment.Outcome == verify.Passed {
				properties = append(properties, b.Property)
			}
		}
		if len(properties) != 0 {
			checks = scope.explore(ctx, variant, properties)
		}
	}
	rank := 0
	for _, b := range baseline {
		trial.Protocol = b.Assessment.Protocol
		check := mutationCheck{Property: b.Property, Assessment: verify.Assessment{Subject: variant.subject, Protocol: trial.Protocol, Outcome: stopped}}
		if err == nil && b.Assessment.Outcome == verify.Passed {
			check, checks = checks[0], checks[1:]
		}
		check.Outcome = mutation.Evaluate(trial, b.Assessment, check.Assessment)
		result.Checks = append(result.Checks, check)
		rank = max(rank, slices.Index(priority, check.Outcome))
	}
	result.Outcome = priority[rank]
	return result, variant
}
