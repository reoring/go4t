package verification

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/reoring/go4t/extract"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/internal/gobridge"
)

type stagedGo struct {
	files   map[string][]byte
	structs map[string]bool // available constructors of an explicit mirror ABI
}

type adapter int

const (
	isolated adapter = iota
	against
	directMirror
)

// Only private copies receive a Go4tReference adapter. Revision comparisons
// need closed bodies on both sides; --against also supports whole packages
// using the generated mirror ABI (including distinct sealed sums).
func stageGo(module *driver.Module, session *extract.Session, slot, path, name string, mode adapter) (stagedGo, error) {
	pkg, err := session.Select(path)
	if err != nil {
		return stagedGo{}, err
	}
	if len(pkg.SFiles) != 0 {
		return stagedGo{}, errors.New("UNSUPPORTED: expected a pure Go package")
	}
	if pkg.Name == "main" {
		return stagedGo{}, errors.New("UNSUPPORTED: --against requires an importable Go package, not main")
	}
	var original map[string][]byte
	if mode == isolated || slices.ContainsFunc(pkg.Imports, func(path string) bool {
		first, _, _ := strings.Cut(path, "/")
		return strings.Contains(first, ".") && !strings.HasPrefix(path, "github.com/reoring/go4t/rt")
	}) {
		loaded, err := session.Load(path)
		if err != nil {
			return stagedGo{}, err
		}
		original, err = loaded.Original(name)
		if err != nil {
			return stagedGo{}, err
		}
	} else {
		original = make(map[string][]byte, len(pkg.GoFiles))
		for _, file := range pkg.GoFiles {
			data, err := os.ReadFile(filepath.Join(pkg.Dir, file))
			if err != nil {
				return stagedGo{}, err
			}
			original[file] = data
		}
	}
	var bridge []byte
	var structs map[string]bool
	if mode == directMirror {
		bridge, structs, err = gobridge.Direct(original, name)
		if err != nil {
			return stagedGo{}, err
		}
	} else {
		bridge, err = gobridge.Source(original, name)
		if err != nil {
			if !errors.Is(err, gobridge.ErrUnsupported) {
				return stagedGo{}, err
			}
			if mode == isolated {
				return stagedGo{}, fmt.Errorf("unsupported Go comparison signature: %w", err)
			}
			bridge = []byte(fmt.Sprintf("package %s\nvar Go4tReference = %s\n", pkg.Name, name))
		}
	}
	if err := module.WritePackage(slot, original); err != nil {
		return stagedGo{}, err
	}
	if err := driver.WriteNew(filepath.Join(module.Dir, slot, "go4t_reference.go"), bridge); err != nil {
		return stagedGo{}, err
	}
	return stagedGo{files: original, structs: structs}, nil
}
