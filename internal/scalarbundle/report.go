package scalarbundle

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/scalarsynth"
	"github.com/reoring/go4t/internal/synth"
	"github.com/reoring/go4t/verify"
)

// Tools describes an invocation. Producer metadata is not an authentication
// mechanism: the checker identifies its own tools separately.
type Tools struct {
	Compiler string `json:"go4t"`
	Go       string `json:"go"`
	Z3       string `json:"z3"`
}

type limits struct {
	Depth   int   `json:"max_depth"`
	Rows    int   `json:"max_rows"`
	Visits  int   `json:"max_tree_visits"`
	QueryMS int64 `json:"query_timeout_ms"`
}

type requirement struct {
	Name   string `json:"name"`
	Role   string `json:"role"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
}

type claim struct {
	Kind     string         `json:"kind"`
	Subject  string         `json:"subject"`
	Premises []string       `json:"premises,omitempty"`
	Method   string         `json:"method"`
	Evidence string         `json:"evidence"`
	Verdict  verify.Verdict `json:"verdict"`
}

type report struct {
	Version      int               `json:"version"`
	Profile      string            `json:"profile"`
	Outcome      string            `json:"outcome"`
	Producer     Tools             `json:"producer"`
	Target       string            `json:"target"`
	Selection    string            `json:"selection"`
	Domain       string            `json:"domain"`
	Assumptions  []string          `json:"assumptions"`
	Limits       limits            `json:"limits"`
	Input        string            `json:"input_sha256"`
	Artifacts    map[string]string `json:"artifacts_sha256"`
	Requirements []requirement     `json:"requirements"`
	Checks       []claim           `json:"checks"`
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func artifacts(name string, f Files) map[string]string {
	m := map[string]string{SourceFile(name): digest(f.Source), IRFile(name): digest(f.IR), EvidenceFile: digest(f.Evidence)}
	if f.Spec != nil {
		m[SpecFile] = digest(f.Spec)
	}
	return m
}

func newReport(in *synth.Input, depth int, producer Tools, inputDigest string) report {
	t := in.Target
	selection := "unique"
	if in.ChooseAny {
		selection = "any"
	}
	r := report{
		Version: Version, Profile: Profile, Outcome: "SYNTHESIZED", Producer: producer,
		Target: t.Name, Selection: selection,
		Domain:      fmt.Sprintf("Int^%d -> %s; signed 64-bit, wrapping arithmetic", len(t.Params), t.Ret.(*ast.TypeName).Name),
		Assumptions: []string{"pure total scalar functions", "go4t law checker", "QF_BV translation and Z3"},
		Limits:      limits{Depth: depth, Rows: scalarsynth.MaxRows, Visits: scalarsynth.MaxTreeVisits, QueryMS: scalarsynth.QueryTimeout.Milliseconds()},
		Input:       inputDigest,
	}
	for _, c := range in.Conditions {
		d := c.Original
		role := "law"
		if c.Independent {
			role = "invariant"
		} else if c.Clause != nil {
			role = "clause"
		}
		r.Requirements = append(r.Requirements, requirement{d.Name, role, d.Pos.Line, d.Pos.Col})
	}
	return r
}

// Keep each query in its own scope. Labels are structured metadata in the
// report, never arbitrary user strings interpolated as solver instructions.
func (r *report) evidence(checks []scalarsynth.Obligation) []byte {
	r.Checks = make([]claim, 1, len(checks)+1)
	r.Checks[0] = claim{Kind: "source-proof", Subject: r.Target, Method: "go4t check", Evidence: SourceFile(r.Target), Verdict: verify.Proved}
	var b bytes.Buffer
	b.WriteString("(set-logic QF_BV)\n")
	for i, q := range checks {
		r.Checks = append(r.Checks, claim{Kind: q.Kind, Subject: q.Subject, Premises: q.Premises, Method: "QF_BV", Evidence: fmt.Sprintf("%s#%d", EvidenceFile, i+1), Verdict: verify.Proved})
		fmt.Fprintf(&b, "; %d %s\n(push)\n", i+1, q.Kind)
		for j, sort := range q.Formula.Sorts {
			fmt.Fprintf(&b, "(declare-const x%d %s)\n", j, sort)
		}
		fmt.Fprintf(&b, "(assert %s)\n(check-sat)\n(pop)\n", q.Formula.Difference)
	}
	return b.Bytes()
}

func jsonBytes(value any) ([]byte, error) {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// Generate collects evidence from the one accepted, frozen implementation.
func Generate(ctx context.Context, in *synth.Input, depth int, producer Tools) (Files, error) {
	result, err := scalarsynth.Synthesize(ctx, in, depth)
	if err != nil {
		return Files{}, err
	}
	r := newReport(in, depth, producer, digest([]byte(in.Entry().Source)))
	f := Files{Source: result.Source, IR: result.IR, Spec: result.Spec, Evidence: r.evidence(result.Checks)}
	r.Artifacts = artifacts(r.Target, f)
	f.Report, err = jsonBytes(r)
	if err != nil {
		return Files{}, err
	}
	return f, nil
}

// Recheck never uses saved claims to decide which checks to run. The original
// request and the saved program determine the checks. The script is compared
// as bytes only, never executed or parsed as solver input.
func Recheck(ctx context.Context, in *synth.Input, f Files, checker Tools) ([]byte, error) {
	var saved report
	saved.Limits.Depth = -1 // distinguish omitted from a legitimate depth of zero
	if err := contract.DecodeStrict(f.Report, &saved); err != nil {
		return nil, fmt.Errorf("invalid %s: %w", ReportFile, err)
	}
	if saved.Version != Version || saved.Profile != Profile {
		return nil, fmt.Errorf("expected %s report version %d; regenerate from the original input", Profile, Version)
	}
	for _, tool := range []string{saved.Producer.Compiler, saved.Producer.Go, saved.Producer.Z3} {
		if strings.TrimSpace(tool) == "" {
			return nil, errors.New("missing producer identity")
		}
	}
	depth := saved.Limits.Depth
	if depth < 0 || depth > scalarsynth.MaxDepth {
		return nil, errors.New("invalid scalar depth limit")
	}
	inputDigest := digest([]byte(in.Entry().Source))
	if saved.Input != inputDigest {
		return nil, errors.New("input digest mismatch")
	}
	actual := artifacts(in.Target.Name, f)
	if !maps.Equal(saved.Artifacts, actual) {
		return nil, errors.New("artifact set or digest mismatch")
	}
	checks, err := scalarsynth.Recheck(ctx, in, depth, f.Source, f.IR, f.Spec)
	if err != nil {
		return nil, err
	}
	want := newReport(in, depth, saved.Producer, inputDigest)
	want.Artifacts = actual
	if !bytes.Equal(want.evidence(checks), f.Evidence) {
		return nil, errors.New("evidence.smt2 does not match reconstructed obligations")
	}
	if !reflect.DeepEqual(saved, want) {
		return nil, errors.New("report does not match the scalar contract, limits or required checks")
	}
	want.Outcome = "RECHECKED"
	return jsonBytes(struct {
		report
		Checker      Tools  `json:"checker"`
		ReportDigest string `json:"report_sha256"`
	}{want, checker, digest(f.Report)})
}
