package discovery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"reflect"

	"github.com/reoring/go4t/internal/symbolic"
	v "github.com/reoring/go4t/verify/discovery"
)

const maxProofBytes = 8 << 20

// Evidence contains only claims and identity, never a search transcript.
// For an independently chosen contract use --require with a reviewed Selection.
type Evidence struct {
	Subject    string      `json:"subject_sha256"`
	Tool       string      `json:"tool"`
	Arithmetic string      `json:"arithmetic"`
	ProofFile  string      `json:"proof_file"`
	Digest     string      `json:"proof_sha256"`
	Selection  v.Selection `json:"selection"`
}
type Bundle struct {
	Files    map[string][]byte
	Evidence Evidence
	Source   []byte
}

func makeBundle(m *symbolic.Model, tool string, files map[string][]byte, selection v.Selection, source []byte) *Bundle {
	return &Bundle{Files: files, Source: source, Evidence: Evidence{Subject: m.Subject, Tool: tool, Arithmetic: "wrapping-int64", ProofFile: m.ProofFile, Digest: fmt.Sprintf("%x", sha256.Sum256(source)), Selection: selection}}
}

func validateSelection(s v.Selection) error {
	if s.Version != 1 || len(s.Laws) == 0 || len(s.Schema.Fields) == 0 || len(s.Schema.Events) == 0 {
		return errors.New("expected version 1 and a nonempty discovery selection")
	}
	seen := make(map[string]bool, len(s.Laws))
	for i, l := range s.Laws {
		if err := validateLaw(s.Schema, l); err != nil {
			return fmt.Errorf("invalid law %d: %w", i, err)
		}
		key := lawKey(l)
		if seen[key] {
			return errors.New("duplicate law in selection")
		}
		seen[key] = true
	}
	return nil
}

// Check the producer's bytes, not a regenerated (and perhaps easier) proof.
func recheck(ctx context.Context, m *symbolic.Model, tool string, files map[string][]byte, b *Bundle) error {
	e := b.Evidence
	if len(b.Source) == 0 || len(b.Source) > maxProofBytes || e.Subject != m.Subject || e.Tool != tool || e.ProofFile != m.ProofFile || e.Arithmetic != "wrapping-int64" || e.Digest != fmt.Sprintf("%x", sha256.Sum256(b.Source)) || !maps.EqualFunc(files, b.Files, bytes.Equal) || !reflect.DeepEqual(e.Selection.Schema, schema(m)) {
		return errors.New("law discovery evidence differs from selected model, semantics, tool or proof")
	}
	if err := validateSelection(e.Selection); err != nil {
		return err
	}
	return checkCertificate(ctx, m, e.Selection.Laws, b.Source)
}
