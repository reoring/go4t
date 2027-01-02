package testprobe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Execute runs in the target's build context. It is not a sandbox. A nil plan
// requests observation; an explicitly empty plan must not select that mode.
func Execute(ctx context.Context, dir string, plan []byte) (Report, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return Report{}, err
	}
	cmd := command(ctx, root, "go", "list", "-mod=readonly", "-json=Dir,Name,TestGoFiles", ".")
	data, err := output(cmd, false)
	if err != nil {
		return Report{}, fmt.Errorf("select Go package: %w", err)
	}
	var meta struct {
		Dir, Name   string
		TestGoFiles []string
	}
	if err := json.Unmarshal(data.Output, &meta); err != nil {
		return Report{}, err
	}
	if meta.Name == "" || !filepath.IsAbs(meta.Dir) {
		return Report{}, errors.New("invalid Go package metadata")
	}
	if len(meta.TestGoFiles) == 0 {
		return Report{Verdict: "UNKNOWN", Reason: "no internal Go tests"}, nil
	}
	p := Package{Dir: meta.Dir, Name: meta.Name}
	for _, name := range meta.TestGoFiles {
		p.Files = append(p.Files, filepath.Join(p.Dir, name))
	}
	tmp, err := os.MkdirTemp("", "go4t-probe-*")
	if err != nil {
		return Report{}, err
	}
	defer os.RemoveAll(tmp)
	build := func(sources map[string][]byte) (Run, error) {
		return compile(ctx, p, tmp, sources)
	}
	if plan != nil {
		return Amplify(p, plan, build)
	}
	return Observe(p, build)
}

func compile(ctx context.Context, p Package, tmp string, sources map[string][]byte) (Run, error) {
	files := make(map[string]string, len(sources))
	for dest, src := range sources {
		if filepath.Dir(dest) != p.Dir || !strings.HasSuffix(dest, "_test.go") {
			return nil, errors.New("instrumentation outside internal tests")
		}
		file := filepath.Join(tmp, filepath.Base(dest))
		if err := os.WriteFile(file, src, 0600); err != nil {
			return nil, err
		}
		files[dest] = file
	}
	data, err := json.Marshal(struct{ Replace map[string]string }{files})
	if err != nil {
		return nil, err
	}
	overlay := filepath.Join(tmp, "overlay.json")
	if err := os.WriteFile(overlay, data, 0600); err != nil {
		return nil, err
	}
	binary := filepath.Join(tmp, "probe.test.exe")
	cmd := command(ctx, p.Dir, "go", "test", "-mod=readonly", "-c", "-vet=off", "-buildvcs=false", "-overlay="+overlay, "-o", binary, ".")
	if _, err := output(cmd, false); err != nil {
		return nil, fmt.Errorf("compile test overlay: %w", err)
	}
	return func(pattern string, env ...string) (Result, error) {
		cmd := command(ctx, p.Dir, binary, "-test.v", "-test.count=1", "-test.run="+pattern)
		cmd.Env = append(cmd.Env, env...)
		return output(cmd, true)
	}, nil
}

func command(ctx context.Context, dir, program string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	cmd.Env = append(cmd.Environ(), "GOPROXY=off", "GOFLAGS=", "KUBECONFIG="+os.DevNull, "USE_EXISTING_CLUSTER=false")
	return cmd
}

// Cap retained child output, including output from a failed calibration.
// Never include test logs in error strings or files under the target package.
type capture struct {
	buf  bytes.Buffer
	full bool
}

func (c *capture) Write(p []byte) (int, error) {
	if c.full || len(p) > (8<<20)-c.buf.Len() {
		c.full = true
		return len(p), nil
	}
	return c.buf.Write(p)
}

func output(cmd *exec.Cmd, testing bool) (Result, error) {
	var out capture
	cmd.Stdout = &out
	if testing {
		cmd.Stderr = &out
	}
	err := cmd.Run()
	if out.full {
		return Result{}, errors.New("Go subprocess output exceeded 8 MiB")
	}
	if err != nil {
		var exit *exec.ExitError
		if !testing || !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return Result{}, err
		}
	}
	return Result{Passed: err == nil, Output: out.buf.Bytes()}, nil
}
