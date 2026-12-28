package contract

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Load checks declarations and artifact bytes before any verification. The
// contract digest covers the file as supplied, not its JSON re-encoding.
func Load(path string, receipts []string, target, scope string) (*Input, error) {
	var in Input
	data, err := readDeclaration(path, &in.Spec)
	if err != nil {
		return nil, err
	}
	claims, err := in.validate(target, scope)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	sum := sha256.Sum256(data)
	in.Digest = hex.EncodeToString(sum[:])
	for _, file := range receipts {
		var r Receipt
		if _, err := readDeclaration(file, &r); err != nil {
			return nil, err
		}
		if claims[r.Assumption] != "assumption" {
			return nil, fmt.Errorf("%s: undeclared assumption %q", file, r.Assumption)
		}
		if err := r.validate(file); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		in.Receipts = append(in.Receipts, r)
	}
	return &in, nil
}

func readDeclaration(path string, dst any) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := decodeStrict(data, dst, true); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return data, nil
}

func (s *Spec) validate(target, scope string) (map[string]string, error) {
	if s.Version != Version {
		return nil, fmt.Errorf("unsupported contract version %d", s.Version)
	}
	if s.Target == "" || s.Target != target {
		return nil, fmt.Errorf("contract target %q does not match %q", s.Target, target)
	}
	if len(s.Projection) == 0 && len(s.Assumptions) == 0 {
		return nil, errors.New("empty contract")
	}
	if err := s.checkScope(scope); err != nil {
		return nil, err
	}
	claims := make(map[string]string, len(s.Projection)+len(s.Assumptions))
	for _, p := range s.Projection {
		if p.ID == "" || p.Stage == "" {
			return nil, errors.New("projection requires id and stage")
		}
		if claims[p.ID] != "" {
			return nil, fmt.Errorf("duplicate contract id %q", p.ID)
		}
		claims[p.ID] = "projection"
		fact := p.Fact != "" && p.Expect != "" && p.Preserve == ""
		preserve := p.Preserve != "" && p.Fact == "" && p.Expect == ""
		if !fact && !preserve {
			return nil, fmt.Errorf("projection %q requires either fact and expect or preserve", p.ID)
		}
	}
	for _, a := range s.Assumptions {
		if a.ID == "" || a.Statement == "" {
			return nil, errors.New("assumption requires id and statement")
		}
		if claims[a.ID] != "" {
			return nil, fmt.Errorf("duplicate contract id %q", a.ID)
		}
		claims[a.ID] = "assumption"
		if a.Evidence != nil && !validPins(*a.Evidence) {
			return nil, fmt.Errorf("assumption %q evidence requires test, immutable build and scope", a.ID)
		}
	}
	return claims, nil
}

func (s *Spec) checkScope(scope string) error {
	if scope != "native" && scope != "explore" {
		return fmt.Errorf("invalid contract scope %q", scope)
	}
	if scope == "explore" && len(s.Projection) != 0 {
		return errors.New("projection is not allowed on explore")
	}
	for _, a := range s.Assumptions {
		if scope == "explore" && a.Stage != "" || scope == "native" && a.Event != "" {
			return fmt.Errorf("assumption %q: invalid selector for %s", a.ID, scope)
		}
	}
	return nil
}

// ValidateSelectors checks resolved names, not whether a stage or event was
// visited. A dependency remains required even when a path does not use it.
func (in *Input) ValidateSelectors(names []string) error {
	for _, p := range in.Projection {
		if !slices.Contains(names, p.Stage) {
			return fmt.Errorf("projection %q: unknown stage %q", p.ID, p.Stage)
		}
	}
	for _, a := range in.Assumptions {
		if a.Stage != "" && !slices.Contains(names, a.Stage) {
			return fmt.Errorf("assumption %q: unknown stage %q", a.ID, a.Stage)
		}
		if a.Event != "" && !slices.Contains(names, a.Event) {
			return fmt.Errorf("assumption %q: unknown event %q", a.ID, a.Event)
		}
	}
	return nil
}

// ValidSHA256 checks the canonical digest spelling used by both observation
// receipts and attributed replay reports.
func ValidSHA256(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func identifier(s string) bool {
	return s != "" && utf8.ValidString(s) && strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) < 0
}

// ValidBuild rejects moving references. A test author, not the verifier, is
// responsible for the immutability of an opaque application build ID.
func ValidBuild(s string) bool {
	if !identifier(s) {
		return false
	}
	name := strings.ToLower(s)
	switch name {
	case "head", "@", "main", "master", "trunk", "develop", "tip", "latest":
		return false
	}
	return !strings.HasPrefix(name, "refs/heads/") && !strings.HasPrefix(name, "refs/remotes/") &&
		!strings.HasPrefix(name, "origin/") && !strings.HasSuffix(name, ":latest")
}

func validPins(p Pins) bool {
	return identifier(p.Test) && ValidBuild(p.Build) && identifier(p.Scope)
}

func (r *Receipt) validate(path string) error {
	if r.Version != Version {
		return fmt.Errorf("unsupported receipt version %d", r.Version)
	}
	if !validPins(r.Pins) {
		return errors.New("receipt requires test, immutable build and scope")
	}
	if r.Outcome != "SUPPORTED" && r.Outcome != "REFUTED" {
		return fmt.Errorf("invalid receipt outcome %q", r.Outcome)
	}
	if !ValidSHA256(r.SubjectSHA256) || !ValidSHA256(r.ContractSHA256) || !ValidSHA256(r.ArtifactSHA256) {
		return errors.New("receipt requires lowercase SHA-256 digests")
	}
	name := r.Artifact
	if !filepath.IsLocal(name) || name == "." || strings.ContainsAny(name, `/\:`) {
		return errors.New("artifact must be a sibling filename")
	}
	dir, _ := filepath.Split(path)
	file := dir + name
	info, err := os.Lstat(file)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("artifact %q must be a regular file, not a directory or symlink", name)
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, actual) {
		return fmt.Errorf("artifact %q replaced while opening", name)
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != r.ArtifactSHA256 {
		return fmt.Errorf("artifact %q: SHA-256 mismatch", name)
	}
	return nil
}
