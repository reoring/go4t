package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/internal/verification"
	"github.com/reoring/go4t/verify"
	a "github.com/reoring/go4t/verify/abstraction"
)

// Only the fixed names below are data inputs. Never pass a directory
// from a review to the loader, compiler or Go toolchain.
const abstractSource = "model/abstract.gt"

type abstractManifest struct {
	Version    int               `json:"version"`
	Subject    string            `json:"subject_sha256"`
	Plan       a.Plan            `json:"plan"`
	Limits     a.Limits          `json:"limits"`
	Counts     a.Counts          `json:"counts"`
	Digests    map[string]string `json:"sha256"`
	Projection bool              `json:"projection,omitempty"`
}

type abstractReview struct {
	manifest abstractManifest
	artifact a.Artifact
	pin      string
}

func abstractSHA(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func abstractJSON(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Match the writer's canonical representation. This also rejects missing
// zero-valued fields, folded keys, duplicate keys and unknown fields.
func decodeAbstract(b []byte, dst any) error {
	if err := json.Unmarshal(b, dst); err != nil {
		return err
	}
	canonical, err := abstractJSON(dst)
	if err != nil || !bytes.Equal(b, canonical) {
		return errors.New("noncanonical or incomplete abstraction data")
	}
	return nil
}

func loadAbstract(dir, pin string) (*abstractReview, error) {
	read := func(name string) ([]byte, error) {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() > 256<<20 {
			return nil, fmt.Errorf("invalid abstraction file %s", name)
		}
		return os.ReadFile(path)
	}
	for _, sub := range []string{dir, filepath.Join(dir, "model")} {
		info, err := os.Lstat(sub)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("not an abstraction directory: %s", sub)
		}
	}
	b, err := read("evidence.json")
	if err != nil {
		return nil, err
	}
	r := &abstractReview{pin: abstractSHA(b)}
	if pin != "" && pin != r.pin {
		return nil, errors.New("abstraction evidence does not match trusted pin")
	}
	m := &r.manifest
	if err := decodeAbstract(b, m); err != nil {
		return nil, err
	}
	r.artifact.Plan = m.Plan
	type part struct {
		name string
		dst  any
	}
	parts := []part{{"quotient.json", &r.artifact.Quotient}, {"certificate.json", &r.artifact.Certificate}, {"explanations.json", nil}, {abstractSource, nil}}
	if m.Projection {
		parts = append(parts, part{"projection.gt", nil})
	}
	if m.Version != 1 || !contract.ValidSHA256(m.Subject) || len(m.Digests) != len(parts) {
		return nil, errors.New("unsupported or incomplete abstraction evidence")
	}
	for _, item := range parts {
		data, err := read(item.name)
		if err != nil {
			return nil, err
		}
		if abstractSHA(data) != m.Digests[item.name] {
			return nil, fmt.Errorf("abstraction digest mismatch: %s", item.name)
		}
		if item.dst != nil {
			if err := decodeAbstract(data, item.dst); err != nil {
				return nil, fmt.Errorf("%s: %w", item.name, err)
			}
		}
	}
	return r, nil
}

// Reconstruct a selector, not a resolved schema, from a named or explicit
// preservation request. The compiler resolves it again from trusted source.
func (r *abstractReview) selector() a.Plan {
	p := r.manifest.Plan
	if p.Name != "" {
		return a.Plan{Name: p.Name, Auto: p.Auto}
	}
	return a.Plan{Invariants: p.Invariants, Conformance: p.Conformance, Progress: p.Progress, Auto: p.Auto}
}

func (r *abstractReview) compare(report verification.AbstractionReport) error {
	if report.Verdict != verify.Exhaustive || report.Artifact == nil || report.Subject != r.manifest.Subject || report.Counts != r.manifest.Counts || !reflect.DeepEqual(report.Artifact.Plan, r.manifest.Plan) {
		return errors.New("abstraction does not match the current model, build, plan or limits")
	}
	b, err := abstractJSON(report.Diagnostics)
	if err != nil || abstractSHA(b) != r.manifest.Digests["explanations.json"] {
		return errors.New("abstraction explanations did not reproduce")
	}
	return nil
}

func publishAbstract(dir string, report verification.AbstractionReport, limits a.Limits, source, mapping []byte, recheck func() error) (string, error) {
	a := report.Artifact
	files := make(map[string][]byte)
	m := abstractManifest{Version: 1, Subject: report.Subject, Plan: a.Plan, Limits: limits, Counts: report.Counts, Digests: map[string]string{abstractSource: abstractSHA(source)}}
	for name, v := range map[string]any{"quotient.json": a.Quotient, "certificate.json": a.Certificate, "explanations.json": report.Diagnostics} {
		b, err := abstractJSON(v)
		if err != nil {
			return "", err
		}
		files[name], m.Digests[name] = b, abstractSHA(b)
	}
	if mapping != nil {
		m.Projection = true
		m.Digests["projection.gt"] = abstractSHA(mapping)
		files["projection.gt"] = mapping
	}
	data, err := abstractJSON(m)
	if err != nil {
		return "", err
	}
	files["evidence.json"] = data
	err = stageReview("abstract", dir, func(staging string) error {
		if err := driver.WriteSources(staging, files); err != nil {
			return err
		}
		if err := os.Mkdir(filepath.Join(staging, "model"), 0700); err != nil {
			return err
		}
		return driver.WriteNew(filepath.Join(staging, abstractSource), source)
	}, recheck)
	return abstractSHA(data), err
}

// Use only the data graph, never the generated source. A progress query has
// its own search limits. Do not let an untrusted review raise those ceilings
// for the concrete correspondence pass.
func (o progressOptions) progressUsing(req verification.ProgressRequest) (verification.ProgressReport, error) {
	var empty verification.ProgressReport
	r, err := loadAbstract(o.abstraction, o.pin)
	if err != nil {
		return empty, err
	}
	l := r.manifest.Limits
	def := abstractLimits()
	exceeds := func(n, bound int) bool { return bound > 0 && (n <= 0 || n > bound) }
	if exceeds(l.States, req.Options.States) || exceeds(l.Edges, req.Options.Edges) || req.Options.Depth >= 0 && (l.Depth < 0 || l.Depth > req.Options.Depth) || l.Timeout <= 0 || l.Timeout > req.Options.Timeout ||
		o.pin == "" && (exceeds(l.Certificate, def.Certificate) || exceeds(l.LiftSteps, def.LiftSteps) || exceeds(l.Predicates, def.Predicates)) {
		return empty, errors.New("abstraction requires higher limits than authorized by this query")
	}
	report, checked, err := verification.ProgressUsing(context.Background(), req, a.Request{Plan: r.selector(), Limits: l, Check: &r.artifact})
	if err != nil {
		return empty, err
	}
	if checked.Verdict != verify.Exhaustive {
		if checked.Verdict == verify.Bounded {
			return report, nil
		}
		return empty, fmt.Errorf("invalid abstraction: %s", checked.Reason)
	}
	if err := r.compare(checked); err != nil {
		return empty, err
	}
	if _, err := loadAbstract(o.abstraction, r.pin); err != nil {
		return empty, err
	}
	return report, nil
}

func checkAbstractSource(ctx context.Context, report verification.AbstractionReport, review *abstractReview) ([]byte, error) {
	if review != nil {
		if err := review.compare(report); err != nil {
			return nil, err
		}
	}
	b, err := verification.EmitAbstraction(ctx, *report.Artifact)
	if err != nil {
		return nil, err
	}
	if review != nil && abstractSHA(b) != review.manifest.Digests[abstractSource] {
		return nil, errors.New("generated model does not match the checked quotient")
	}
	return b, nil
}
