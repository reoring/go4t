package runtimefs

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Only verification drivers need these sources. Do not change the runtime
// cache identity or publish the verification engines with ordinary builds.
//
//go:embed verify/verify.go verify/failure.go verify/finite/*.go verify/induction/*.go verify/population/*.go verify/temporal/*.go verify/conformance/*.go verify/abstraction/*.go explore/*.go
//go:embed verify/shrink/*.go verify/linear/*.go
//go:embed verify/decision/*.go verify/property/*.go verify/simulation/*.go verify/reach/*.go verify/mutation/*.go
//go:embed verify/guidance/*.go verify/observation/*.go
var engines embed.FS

// WriteEngines adds the executable verification libraries to a private runtime.
func WriteEngines(dir string) error {
	return fs.WalkDir(engines, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || strings.HasSuffix(path, "_test.go") {
			return err
		}
		target := filepath.Join(dir, filepath.FromSlash(path))
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := engines.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}
