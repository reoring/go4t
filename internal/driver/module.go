// Package driver prepares Go build modules and runs compiled verification drivers.
package driver

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	runtimefs "github.com/reoring/go4t"
	"github.com/reoring/go4t/types"
)

// Module holds the build directory until Close. Only private directories are removed.
type Module struct {
	Dir     string
	tempDir string
}

// PrepareBuildModule retains a usable surrounding module; otherwise it supplies
// the runtime carried by this compiler without changing the user's directory.
func PrepareBuildModule(root string) (*Module, error) {
	if root != "" {
		return &Module{Dir: root}, nil
	}
	dir, err := os.MkdirTemp("", "go4t-module-")
	if err != nil {
		return nil, err
	}
	m := &Module{Dir: dir, tempDir: dir}
	if err := runtimefs.Write(filepath.Join(dir, "go4t")); err != nil {
		m.Close()
		return nil, err
	}
	mod := fmt.Sprintf("module go4trun\n\ngo %s\n\nrequire github.com/reoring/go4t v0.0.0\n\nreplace github.com/reoring/go4t => ./go4t\n", runtimefs.GoVersion())
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o644); err != nil {
		m.Close()
		return nil, err
	}
	return m, nil
}

// New prepares a private module with the executable verification engines.
func New() (*Module, error) {
	m, err := PrepareBuildModule("")
	if err != nil {
		return nil, err
	}
	if err := runtimefs.WriteEngines(filepath.Join(m.Dir, "go4t")); err != nil {
		m.Close()
		return nil, err
	}
	return m, nil
}

// Temporary reports whether the compiler supplied the build module.
func (m *Module) Temporary() bool { return m.tempDir != "" }

func (m *Module) Close() {
	if m.Temporary() {
		os.RemoveAll(m.tempDir)
		m.tempDir = ""
	}
}

// CheckForeign retains the explicit-extern contract outside application modules.
// go: bindings have already been resolved in the selected module by the adapter.
func (m *Module) CheckForeign(program *types.Program) error {
	if !m.Temporary() {
		return nil
	}
	foreign := ""
	for name, function := range program.Funcs {
		if strings.HasPrefix(program.Owners[name], "go:") {
			continue
		}
		if ref := function.Decl.Extern; ref != nil {
			path := ref.ImportPath
			if path != "github.com/reoring/go4t/rt" && !strings.HasPrefix(path, "github.com/reoring/go4t/rt/") && (foreign == "" || path < foreign) {
				foreign = path
			}
		}
	}
	if foreign != "" {
		return fmt.Errorf("extern %q requires a Go module: run inside a directory with go.mod that provides it", foreign)
	}
	return nil
}

// WritePackage stages an original or generated package in a fresh directory.
func (m *Module) WritePackage(slot string, files map[string][]byte) error {
	if !filepath.IsLocal(slot) {
		return fmt.Errorf("invalid package directory %q", slot)
	}
	dir := filepath.Join(m.Dir, slot)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	return WriteSources(dir, files)
}

// WriteSources writes the Go files of one package into an existing directory.
func WriteSources(dir string, files map[string][]byte) error {
	for name, source := range files {
		if !filepath.IsLocal(name) || filepath.Base(name) != name {
			return fmt.Errorf("invalid source file name %q", name)
		}
		if err := os.WriteFile(filepath.Join(dir, name), source, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// WriteNew writes an additional source or output file without replacing one.
func WriteNew(name string, data []byte) error {
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}
