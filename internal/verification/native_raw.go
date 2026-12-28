package verification

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/internal/gobridge"
	"github.com/reoring/go4t/internal/native"
	"github.com/reoring/go4t/verify"
)

// CompareRaw compiles the actual replacement alongside the renamed original in
// its own package. Neither the finite projection nor a reconstructed Go result
// participates in deciding equality. The caller owns snapshot revalidation.
func CompareRaw(ctx context.Context, p *native.Plan, domain native.Domain, candidate native.Candidate) (native.RawEvidence, error) {
	if err := ctx.Err(); err != nil {
		return native.RawEvidence{}, err
	}
	if err := checkRawDomain(p.Ref.Input, domain); err != nil {
		return native.RawEvidence{}, err
	}
	dir, err := os.MkdirTemp("", "go4t-raw-")
	if err != nil {
		return native.RawEvidence{}, err
	}
	defer os.RemoveAll(dir)
	dir, err = filepath.Abs(dir)
	if err != nil {
		return native.RawEvidence{}, err
	}
	report := filepath.Join(dir, "report.json")
	overlay, err := stageRaw(dir, report, p, domain, candidate)
	if err != nil {
		return native.RawEvidence{}, err
	}
	// Compile in the selected build context, including tags, workspaces and
	// local replacements. Test vet doesn't reliably support overlay-only files.
	// Running the binary directly avoids test caching and lets cancellation
	// terminate the test itself, not just its parent go command.
	binary := filepath.Join(dir, "raw.test.exe")
	build := exec.CommandContext(ctx, "go", "test", "-c", "-vet=off", "-buildvcs=false", "-overlay="+overlay, "-o", binary)
	// Preserve automatic or explicit vendor selection. A caller opting into
	// module edits must not let previously unseen test imports edit go.mod.
	if strings.Contains(p.Ref.Build["GOFLAGS"], "-mod=mod") {
		build.Args = append(build.Args, "-mod=readonly")
	}
	build.Args = append(build.Args, ".")
	build.Dir = p.Ref.Dir
	if err := rawCommand(ctx, build, "build"); err != nil {
		return native.RawEvidence{}, err
	}
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	run := exec.CommandContext(runCtx, binary, "-test.run=^"+gobridge.NativeTestName+"$", "-test.count=1")
	run.Dir = dir
	if err := rawCommand(runCtx, run, "run"); err != nil {
		if runCtx.Err() == context.DeadlineExceeded {
			return native.RawEvidence{Report: verify.Report{Verdict: verify.Bounded, Reason: "execution timeout"}}, nil
		}
		return native.RawEvidence{}, err
	}
	raw, err := rawEvidence(report, p.Stages, domain.Expected)
	if err != nil {
		return native.RawEvidence{}, err
	}
	return raw.validate(p, domain)
}

func rawCommand(ctx context.Context, cmd *exec.Cmd, phase string) error {
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("%s native raw comparison: %w: %s", phase, err, bytes.TrimSpace(out))
	}
	return nil
}

// Only validated declaration-order axis paths may become Go lvalues. Check
// the declared product independently, even if a mismatch stops the walk early.
func checkRawDomain(input types.Type, d native.Domain) error {
	record, _ := input.Underlying().(*types.Struct)
	n := 1
	if record != nil {
		n = record.NumFields()
	}
	if n != len(d.Axes) {
		return fmt.Errorf("expected %d raw input axes, got %d", n, len(d.Axes))
	}
	count := uint64(1)
	for i, a := range d.Axes {
		path := "x"
		if record != nil {
			path += "." + record.Field(i).Name()
		}
		width := uint64(len(a.Values))
		if a.Path != path || width == 0 || count > d.Expected/width {
			return fmt.Errorf("invalid raw domain for %s", path)
		}
		count *= width
	}
	if count != d.Expected {
		return fmt.Errorf("raw domain has %d inputs, expected %d", count, d.Expected)
	}
	return nil
}

func stageRaw(dir, report string, p *native.Plan, domain native.Domain, candidate native.Candidate) (string, error) {
	ref := p.Ref
	input := filepath.Join(dir, "axes.json")
	axes, err := json.Marshal(domain.Axes)
	if err != nil {
		return "", err
	}
	if err := driver.WriteNew(input, axes); err != nil {
		return "", err
	}
	var probe []byte
	if len(p.Projection) != 0 {
		probe, err = gobridge.NativeProbe(p, candidate)
		if err != nil {
			return "", err
		}
	}
	test, name, err := gobridge.NativeTest(p, domain, candidate, input, report)
	if err != nil {
		return "", err
	}
	original, err := os.ReadFile(ref.Path)
	if err != nil {
		return "", err
	}
	pos := ref.Fset.PositionFor(ref.Decl.Name.Pos(), false) // ignore //line directives
	if pos.Filename != ref.Path || pos.Offset > len(original) || !bytes.HasPrefix(original[pos.Offset:], []byte(ref.Name)) {
		return "", fmt.Errorf("native reference %s no longer matches %s", ref.Name, ref.Path)
	}
	original = slices.Replace(original, pos.Offset, pos.Offset+len(ref.Name), []byte(name)...)
	// Never shadow an existing package file, even an inactive one. Keep the
	// new files free of platform and build-tag suffixes.
	stem := "go4t_raw_" + strings.TrimPrefix(filepath.Base(dir), "go4t-raw-")
	type source struct {
		path string
		data []byte
	}
	files := []source{
		{ref.Path, original},
		{filepath.Join(ref.Dir, stem+".go"), candidate.Source},
		{filepath.Join(ref.Dir, stem+"_test.go"), test},
	}
	if probe != nil {
		files = append(files, source{filepath.Join(ref.Dir, stem+"_probe_test.go"), probe})
	}
	replace := make(map[string]string, len(files))
	for i, file := range files {
		if i != 0 {
			if _, err := os.Lstat(file.path); !os.IsNotExist(err) {
				return "", fmt.Errorf("native overlay file unavailable: %s", file.path)
			}
		}
		backing := filepath.Join(dir, filepath.Base(file.path))
		if err := driver.WriteNew(backing, file.data); err != nil {
			return "", err
		}
		replace[file.path] = backing
	}
	data, err := json.Marshal(struct{ Replace map[string]string }{replace})
	if err != nil {
		return "", err
	}
	overlay := filepath.Join(dir, "overlay.json")
	return overlay, driver.WriteNew(overlay, data)
}

// Only the selected test writes this private file. A zero exit (e.g. TestMain
// didn't run m.Run), stdout from user code, or a partial walk is not evidence.
func rawEvidence(path string, stages []native.Stage, expected uint64) (rawReport, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return rawReport{}, fmt.Errorf("missing native raw comparison evidence: %w", err)
	}
	var e rawReport
	if err := contract.DecodeStrict(data, &e); err != nil {
		return rawReport{}, fmt.Errorf("invalid native raw comparison evidence: %w", err)
	}
	if !validRawEvidence(e.RawEvidence, stages, expected) {
		return rawReport{}, fmt.Errorf("invalid native raw comparison evidence: %s after %d of %d inputs", e.Verdict, e.Checked, expected)
	}
	return e, nil
}

func validRawEvidence(e native.RawEvidence, stages []native.Stage, expected uint64) bool {
	if e.Checked == 0 || e.Checked > expected || len(e.Covered) != len(stages) || e.Reason != "" || e.Events != nil {
		return false
	}
	switch e.Verdict {
	case verify.Exhaustive:
		if e.Checked != expected || e.Inputs != nil || e.Want != nil || e.Got != nil || e.Facts != nil {
			return false
		}
	case verify.Counterexample:
		if len(e.Inputs) != 1 || e.Inputs[0] == nil || e.Want == nil || e.Got == nil || len(e.Facts) != len(stages) {
			return false
		}
	default:
		return false
	}
	for _, s := range stages {
		n := e.Covered[s.Alias]
		if n == 0 || n > e.Checked || n > uint64(1)<<len(s.Axes) {
			return false
		}
		if e.Verdict == verify.Counterexample && !validRow(e.Facts[s.Alias], s.Axes) {
			return false
		}
	}
	return true
}
