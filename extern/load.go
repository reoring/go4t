// Package extern analyzes Go packages and shares their foreign-function contracts
// between the binding generator and the go4t code generator.
package extern

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"strings"
)

// Function describes an exported package-level Go function, including its exact
// parameter and result types. Methods are not package-level extern targets.
type Function struct {
	Name      string
	Signature *types.Signature
}

// Package contains exported functions and methods in lexical name order.
type Package struct {
	Path                           string
	Name                           string
	Functions                      []Function
	Methods                        []Method
	goPackage                      *types.Package
	imports                        []*types.Package
	jsonMarshaler, jsonUnmarshaler *types.Interface
}

// Lookup finds an exported function by its Go name.
func (p *Package) Lookup(name string) (Function, bool) {
	for _, f := range p.Functions {
		if f.Name == name {
			return f, true
		}
	}
	return Function{}, false
}

// Loader caches packages for one compilation. Its zero value is ready to use;
// Dir, if set, selects the module context in which go list resolves imports.
// It does not cache across compilations, so edits to a Go dependency are visible.
type Loader struct {
	Dir          string
	packages     map[string]*Package
	exports      map[string]string
	exportHashes map[string][sha256.Size]byte
	dependencies map[string][]string
	importer     types.Importer
}

// ExportFile returns the export-data file recorded by Load for path (including
// its dependencies), or an empty string if no export data has been loaded.
func (l *Loader) ExportFile(path string) string {
	return l.exports[path]
}

// Dependencies returns the direct imports recorded by Load's go list data,
// including entries for dependencies of the requested package. Unknown paths
// have no recorded imports. The returned slice must not be modified.
func (l *Loader) Dependencies(path string) []string {
	return l.dependencies[path]
}

// ExportHash hashes the actual export-data bytes, not their path or timestamp.
// Call Load first so module replacements and build constraints are resolved.
// Immutable export files shared by direct imports are hashed once per loader.
func (l *Loader) ExportHash(path string) ([sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	file := l.ExportFile(path)
	if file == "" {
		return sum, fmt.Errorf("no export data for %q", path)
	}
	if sum, ok := l.exportHashes[file]; ok {
		return sum, nil
	}
	input, err := os.Open(file)
	if err != nil {
		return sum, err
	}
	defer input.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, input); err != nil {
		return sum, err
	}
	hash.Sum(sum[:0])
	if l.exportHashes == nil {
		l.exportHashes = make(map[string][sha256.Size]byte)
	}
	l.exportHashes[file] = sum
	return sum, nil
}

// Preload resolves export files for a set of imports in one Go invocation.
// Subsequent Load calls still validate signatures using the ordinary importer,
// but do not repeat dependency discovery for every independent package.
// Call after generating all companion packages, before loading any of them.
func (l *Loader) Preload(paths []string) error {
	var pending []string
	seen := make(map[string]bool, len(paths))
	for _, path := range paths {
		if path == "" || strings.HasPrefix(path, "-") || strings.Contains(path, "...") {
			return fmt.Errorf("invalid Go import path %q", path)
		}
		if _, known := l.dependencies[path]; !known && !seen[path] {
			pending = append(pending, path)
			seen[path] = true
		}
	}
	if len(pending) == 0 {
		return nil
	}
	// JSON views need these interfaces even when no requested package imports
	// encoding/json. Include them in the same invocation, not a separate Load.
	if l.importer == nil && !seen["encoding/json"] {
		pending = append(pending, "encoding/json")
	}
	_, err := l.list(pending...)
	return err
}

// Import implements types.Importer for checking generated Go against the same
// export data as its bindings, without constructing foreign function adapters.
func (l *Loader) Import(path string) (*types.Package, error) {
	if _, known := l.dependencies[path]; !known {
		if err := l.Preload([]string{path}); err != nil {
			return nil, err
		}
	}
	return l.importer.Import(path)
}

// Load resolves a package using the active Go toolchain, module replacements,
// build constraints and export data. Only the standard library is required.
func (l *Loader) Load(path string) (*Package, error) {
	if p := l.packages[path]; p != nil {
		return p, nil
	}
	if path == "" || strings.HasPrefix(path, "-") || strings.Contains(path, "...") {
		return nil, fmt.Errorf("invalid Go import path %q", path)
	}
	// JSON views must use the same importer as the package being bound.
	// Load its interfaces even when the package only implements their methods
	// structurally and does not import encoding/json itself.
	if l.importer == nil && path != "encoding/json" {
		if _, err := l.Load("encoding/json"); err != nil {
			return nil, err
		}
	}
	target := path
	if _, known := l.dependencies[path]; !known {
		var err error
		target, err = l.list(path)
		if err != nil {
			return nil, err
		}
	}
	pkg, err := l.importer.Import(target)
	if err != nil {
		return nil, fmt.Errorf("read Go package %q: %w", path, err)
	}
	p := &Package{Path: pkg.Path(), Name: pkg.Name(), goPackage: pkg}
	jsonPackage, err := l.importer.Import("encoding/json")
	if err != nil {
		return nil, fmt.Errorf("read JSON interfaces: %w", err)
	}
	p.jsonMarshaler = jsonPackage.Scope().Lookup("Marshaler").Type().Underlying().(*types.Interface)
	p.jsonUnmarshaler = jsonPackage.Scope().Lookup("Unmarshaler").Type().Underlying().(*types.Interface)
	// Export-data dependencies can have only the names referenced by this
	// package populated. Import direct dependencies explicitly so interface
	// discovery sees their complete exported scopes, not just those names.
	for _, dependency := range l.Dependencies(target) {
		if dependency == "C" {
			continue // cgo's pseudo-package has no exported Go interfaces
		}
		imported, err := l.importer.Import(dependency)
		if err != nil {
			return nil, fmt.Errorf("read Go dependency %q of %q: %w", dependency, path, err)
		}
		p.imports = append(p.imports, imported)
	}
	for _, name := range pkg.Scope().Names() {
		if f, ok := pkg.Scope().Lookup(name).(*types.Func); ok && f.Exported() {
			p.Functions = append(p.Functions, Function{Name: name, Signature: f.Type().(*types.Signature)})
		}
	}
	p.Methods = exportedMethods(pkg)
	l.packages[path] = p
	return p, nil
}

// list records the whole dependency graph in the same invocation that resolves
// export files. Loading a recorded dependency needs no further Go command.
func (l *Loader) list(paths ...string) (string, error) {
	context := "Go packages"
	if len(paths) == 1 {
		context = fmt.Sprintf("Go package %q", paths[0])
	}
	args := append([]string{"list", "-json", "-export", "-deps"}, paths...)
	cmd := exec.Command("go", args...)
	cmd.Dir = l.Dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("load %s: %s", context, strings.TrimSpace(stderr.String()))
	}
	if l.exports == nil {
		l.exports = make(map[string]string)
		l.dependencies = make(map[string][]string)
		l.packages = make(map[string]*Package)
		l.importer = importer.ForCompiler(token.NewFileSet(), "gc", func(path string) (io.ReadCloser, error) {
			file := l.exports[path]
			if file == "" {
				return nil, fmt.Errorf("no export data for %q", path)
			}
			return os.Open(file)
		})
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	var target string
	targets := 0
	for {
		var listed struct {
			ImportPath string
			Export     string
			DepOnly    bool
			Imports    []string
		}
		if err := decoder.Decode(&listed); err == io.EOF {
			break
		} else if err != nil {
			return "", fmt.Errorf("decode go list for %s: %w", context, err)
		}
		l.exports[listed.ImportPath] = listed.Export
		l.dependencies[listed.ImportPath] = listed.Imports
		if !listed.DepOnly {
			target = listed.ImportPath
			targets++
		}
	}
	if len(paths) == 1 {
		if targets == 0 {
			return "", fmt.Errorf("no Go package for %q", paths[0])
		}
		if targets != 1 {
			return "", fmt.Errorf("expected one Go package for %q", paths[0])
		}
	}
	if targets != len(paths) {
		return "", fmt.Errorf("expected %d Go packages for %q, got %d", len(paths), paths, targets)
	}
	return target, nil
}

// SignatureString prints a stable Go signature without parameter names.
func SignatureString(sig *types.Signature) string {
	tuple := func(t *types.Tuple) *types.Tuple {
		vars := make([]*types.Var, t.Len())
		for i := range vars {
			vars[i] = types.NewVar(token.NoPos, nil, "", t.At(i).Type())
		}
		return types.NewTuple(vars...)
	}
	// Preserve type parameter names for diagnostics on unsupported generic funcs.
	if sig.TypeParams().Len() != 0 {
		return types.TypeString(sig, nil)
	}
	return types.TypeString(types.NewSignatureType(nil, nil, nil, tuple(sig.Params()), tuple(sig.Results()), sig.Variadic()), nil)
}
