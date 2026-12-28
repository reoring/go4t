package extract

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/reoring/go4t/extern"
	"github.com/reoring/go4t/internal/gosource"
	"github.com/reoring/go4t/internal/native"
)

// Query the selected toolchain in the package directory, not the compiler's
// own runtime. GOFLAGS includes build tags set through go env -w as well.
func goEnvironment(dir string) (map[string]string, error) {
	cmd := exec.Command("go", "env", "-json", "GOVERSION", "GOROOT", "GOTOOLCHAIN", "GOEXPERIMENT",
		"GOOS", "GOARCH", "CGO_ENABLED", "GOFLAGS", "GOMOD", "GOWORK",
		"GO386", "GOAMD64", "GOARM", "GOARM64", "GOMIPS", "GOMIPS64", "GOPPC64", "GORISCV64", "GOWASM")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go env: %w", err)
	}
	var env map[string]string
	if err := json.Unmarshal(out, &env); err != nil {
		return nil, fmt.Errorf("decode go env: %w", err)
	}
	return env, nil
}

// Fingerprint the same dependency graph that supplied the importer's export
// data. Go's export cache paths identify the built archives by content; do
// not read all the archives or compile the target package to recheck them.
func loadImports(p gosource.Package, build map[string]string) (*extern.Loader, error) {
	loader := &extern.Loader{Dir: p.Dir}
	if err := loader.Preload(p.Imports); err != nil {
		return nil, err
	}
	// Start at the selected imports: the loader can also preload packages
	// for unrelated interfaces. Each transitive dependency counts only once.
	exports := make(map[string]string)
	var visit func(string)
	visit = func(path string) {
		if _, seen := exports[path]; seen {
			return
		}
		exports[path] = loader.ExportFile(path)
		for _, dep := range loader.Dependencies(path) {
			visit(dep)
		}
	}
	for _, path := range p.Imports {
		visit(path)
	}
	h := sha256.New()
	_ = json.NewEncoder(h).Encode(exports) // sorted by import path
	build["dependencies_sha256"] = hex.EncodeToString(h.Sum(nil))
	return loader, nil
}

// The initial digest uses the bytes passed to the parser, not a later read
// of the same paths. Only a recheck reads fresh content (without reparsing).
func nativeDigest(p gosource.Package, build map[string]string, hashes [][sha256.Size]byte) (string, error) {
	if p.Name == "main" || len(p.SFiles) != 0 {
		return "", fmt.Errorf("%s: native comparison requires an importable pure Go package", p.Dir)
	}
	mod := build["GOMOD"]
	if p.Module == nil || mod == "" || mod == os.DevNull {
		return "", fmt.Errorf("%s: native comparison requires a Go module", p.Dir)
	}
	if flags := build["GOFLAGS"]; strings.Contains(flags, "-overlay=") || strings.Contains(flags, "-modfile=") {
		return "", fmt.Errorf("native comparison does not support -overlay or -modfile in GOFLAGS")
	}
	build["package"] = p.ImportPath
	build["go_version"] = p.Module.GoVersion
	// Include replacement directives even if two replacements happen to
	// export identical types. Workspace replacements take precedence.
	for _, key := range []string{"GOMOD", "GOWORK"} {
		path := build[key]
		if path == "" || path == "off" {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		build[key+"_sha256"] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	if hashes == nil {
		hashes = make([][sha256.Size]byte, len(p.GoFiles))
		for i, name := range p.GoFiles {
			data, err := os.ReadFile(filepath.Join(p.Dir, name))
			if err != nil {
				return "", err
			}
			hashes[i] = sha256.Sum256(data)
		}
	}
	h := sha256.New()
	enc := json.NewEncoder(h)
	_ = enc.Encode(build)
	_ = enc.Encode(p.GoFiles)
	for i := range hashes {
		h.Write(hashes[i][:])
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// RecheckNative bypasses the session cache and rejects a change in selection,
// source, dependencies or toolchain before running or publishing a candidate.
func RecheckNative(ref *native.Reference) error {
	if ref == nil || ref.Digest == "" {
		return fmt.Errorf("missing native reference snapshot")
	}
	p, err := gosource.Select(ref.Path)
	if err != nil {
		return fmt.Errorf("native reference selection changed: %w", err)
	}
	build, err := goEnvironment(p.Dir)
	if err != nil {
		return err
	}
	if len(p.Imports) != 0 {
		if _, err := loadImports(p, build); err != nil {
			return err
		}
	}
	digest, err := nativeDigest(p, build, nil)
	if err != nil {
		return err
	}
	if digest != ref.Digest {
		return fmt.Errorf("native reference %s: Go build or source changed", ref.Name)
	}
	return nil
}
