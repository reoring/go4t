// Package gosource selects local Go source files for extraction and verification.
package gosource

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// ErrNoFiles distinguishes a directory excluded by the current build from
// a broken package. Explicit extraction still treats either as an error.
var ErrNoFiles = errors.New("no Go source selected by the current build")

// Package contains metadata for the active, non-test build of one package.
type Package struct {
	Dir        string
	Name       string
	ImportPath string
	GoFiles    []string
	CgoFiles   []string
	SFiles     []string
	Imports    []string
	Module     *struct{ GoVersion string }
}

// Select asks Go to honor GOFLAGS, build constraints and platform suffixes.
// A source file selects its containing package, including sibling files, and
// must itself be part of that build.
func Select(path string) (Package, error) {
	return Selector(nil).Select(path)
}

// A Selector reuses directory listings for one fixed build. A nil Selector
// performs a standalone selection without retaining the result.
type Selector map[string]Package

// Select validates the requested file even on a directory cache hit.
func (s Selector) Select(path string) (Package, error) {
	stat, err := os.Stat(path)
	if err != nil {
		return Package{}, err
	}
	dir, file := path, ""
	if !stat.IsDir() {
		dir, file = filepath.Dir(path), filepath.Base(path)
	}
	key, err := filepath.Abs(dir)
	if err != nil {
		return Package{}, err
	}
	p, ok := s[key]
	if !ok {
		p, err = listPackage(dir)
		if err != nil {
			return Package{}, err
		}
		if s != nil {
			s[key] = p
		}
	}
	if file != "" && !slices.Contains(p.GoFiles, file) {
		return Package{}, fmt.Errorf("%s: not selected by the current Go build", path)
	}
	return p, nil
}

func listPackage(dir string) (Package, error) {
	list := func() *exec.Cmd {
		cmd := exec.Command("go", "list", "-json=Dir,Name,ImportPath,GoFiles,CgoFiles,SFiles,Imports,Module", ".")
		cmd.Dir = dir
		return cmd
	}
	data, err := list().Output()
	if exit, ok := err.(*exec.ExitError); ok && (bytes.Contains(exit.Stderr, []byte("go.mod file not found")) || bytes.Contains(exit.Stderr, []byte("cannot find main module"))) {
		// Standalone Go snippets need not belong to a module.
		cmd := list()
		cmd.Env = append(cmd.Environ(), "GO111MODULE=off")
		data, err = cmd.Output()
	}
	if exit, ok := err.(*exec.ExitError); ok {
		msg := strings.TrimSpace(string(exit.Stderr))
		// go list emits no package JSON when every file is build-constrained.
		if abs, err := filepath.Abs(dir); err == nil && !strings.Contains(msg, "\n") &&
			strings.HasSuffix(msg, "build constraints exclude all Go files in "+abs) {
			return Package{}, fmt.Errorf("%s: %w", dir, ErrNoFiles)
		}
		return Package{}, fmt.Errorf("go list %s: %s", dir, msg)
	}
	if err != nil {
		return Package{}, err
	}
	var p Package
	if err := json.Unmarshal(data, &p); err != nil {
		return Package{}, fmt.Errorf("decode go list: %w", err)
	}
	if len(p.CgoFiles) > 0 {
		return Package{}, fmt.Errorf("%s: unsupported cgo package", dir)
	}
	if len(p.GoFiles) == 0 {
		return Package{}, fmt.Errorf("%s: %w", dir, ErrNoFiles)
	}
	return p, nil
}
