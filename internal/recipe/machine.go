package recipe

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/internal/machinesynth"
	"github.com/reoring/go4t/verify"
)

// The enabling state has already been selected by the binding. Unlike a
// typed user's Bool, this bit always means maintain. The shared policy proves
// the composition for both inputs and owns the entire child action table.
const machineIntent = `
type Intent = Maintain | Pause
func intent(enabled Bool) Intent { if enabled { Maintain } else { Pause } }
`

// GenerateMachine writes only to a private staging directory. No public API
// accepts a precomputed result or an external IR as permission to write.
func GenerateMachine(ctx context.Context, source, mapping []byte, staging string) error {
	b, err := parseMachineBinding(mapping)
	if err != nil {
		return fmt.Errorf("machine binding: %w", err)
	}
	m, err := machinesynth.Synthesize(ctx, string(source))
	if err != nil {
		return err
	}
	if err := b.validate(m.IR); err != nil {
		return err
	}
	program := header + string(m.Source)
	if b.ConfigMap != nil {
		program += machineIntent + fmt.Sprintf(policy, "Pause", "Maintain")
	}
	pkg, err := specialize(program, "operator")
	if err != nil {
		return fmt.Errorf("machine policy: %w", err)
	}
	adapter, err := b.adapter(pkg.Exports)
	if err != nil {
		return err
	}
	files := map[string][]byte{"source/machine.gt": pkg.Sources["policy.gt"], "binding.json": mapping, "operator/reconciler.go": adapter}
	delete(pkg.Sources, "policy.gt")
	for name, data := range pkg.Sources {
		if !filepath.IsLocal(name) || filepath.Base(name) != name || files["operator/"+name] != nil {
			return fmt.Errorf("invalid or conflicting generated file %q", name)
		}
		files["operator/"+name] = data
	}
	for name, value := range map[string]any{"crd.yaml": b.crd(m.IR.Types.State), "machine.ir.json": m.IR} {
		data, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			return err
		}
		files[name] = append(data, '\n')
	}
	for _, dir := range []string{"source", "operator"} {
		if err := os.Mkdir(filepath.Join(staging, dir), 0700); err != nil {
			return err
		}
	}
	artifacts := make(map[string]string, len(files))
	for name, data := range files {
		if err := driver.WriteNew(filepath.Join(staging, name), data); err != nil {
			return err
		}
		artifacts[name] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	if err := b.verifyOperator(ctx, filepath.Join(staging, "operator"), pkg.Exports, m.IR); err != nil {
		return err
	}
	report := map[string]any{
		"version": 1, "profile": "history", "kind": b.Kind,
		"requirements_sha256": fmt.Sprintf("%x", sha256.Sum256(source)), "binding_sha256": artifacts["binding.json"],
		"limits": map[string]int{"max_rows": machinesynth.MaxRows, "max_tables": machinesynth.MaxTables, "max_events": machineLimit},
		"search": m.Search, "traversal": verify.Exhaustive, "history": m.History,
		"row_proofs":       verify.Report{Verdict: verify.Proved, Checked: uint64(len(m.IR.Rows))},
		"initial":          m.IR.Machine.Initial,
		"step":             verify.Report{Verdict: verify.Exhaustive, Checked: uint64(len(m.IR.Rows))},
		"artifacts_sha256": artifacts,
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	return driver.WriteNew(filepath.Join(staging, "report.json"), append(data, '\n'))
}
