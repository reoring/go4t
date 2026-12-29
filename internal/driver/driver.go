package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/reoring/go4t/verify"
)

// Head is the common preamble of generated verification mains.
const Head = `package main
import (
 "os"
 "encoding/json"
 candidate "go4trun/candidate"
 "github.com/reoring/go4t/verify"
)
`

// GoBuildCommand keeps VCS metadata for user binaries, not temporary executables.
func GoBuildCommand(ctx context.Context, root, source, output string, temporary bool) *exec.Cmd {
	args := make([]string, 0, 5)
	args = append(args, "build")
	if temporary {
		args = append(args, "-buildvcs=false")
	}
	args = append(args, "-o", output, source)
	build := exec.CommandContext(ctx, "go", args...)
	build.Dir = root
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	return build
}

func (m *Module) binary() string { return filepath.Join(m.Dir, "driver") }

// Build compiles a verification main once, outside any individual run's budget.
func (m *Module) Build(ctx context.Context, source string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(m.Dir, "main.go"), []byte(source), 0o600); err != nil {
		return err
	}
	build := GoBuildCommand(ctx, m.Dir, ".", m.binary(), true)
	build.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	if err := build.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return fmt.Errorf("build verification driver: %w", err)
	}
	return nil
}

var errReport = errors.New("expected a single verification report; check that the package does not write to stdout")

// Run executes the compiled driver with a fresh timeout and reads exactly one
// report. The engine and the interpretation of the evidence belong to the caller.
func (m *Module) Run(ctx context.Context, timeout time.Duration, stdin []byte, args ...string) (verify.Report, error) {
	var report verify.Report
	if err := m.RunJSON(ctx, timeout, stdin, &report, args...); err != nil {
		if err == context.DeadlineExceeded {
			return verify.Report{Verdict: verify.Bounded, Reason: "execution timeout"}, nil
		}
		return verify.Report{}, err
	}
	if report.Verdict == "" {
		return verify.Report{}, errReport
	}
	return report, nil
}

// RunJSON transports one typed result for engines with their own evidence.
// The caller validates completeness; timeouts are never successful results.
func (m *Module) RunJSON(ctx context.Context, timeout time.Duration, stdin []byte, result any, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.binary(), args...)
	cmd.Dir = m.Dir
	cmd.Stderr = os.Stderr
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("run verification driver: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber() // witness int64 values must survive the process boundary
	if err := dec.Decode(result); err != nil {
		if !json.Valid(out) {
			return errReport
		}
		return err
	}
	if len(bytes.Trim(out[dec.InputOffset():], " \t\r\n")) != 0 {
		return errReport
	}
	return nil
}
