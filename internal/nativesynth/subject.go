package nativesynth

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/native"
)

// Use the bytes seen by the parser and the build selection, not absolute
// checkout paths. The existing path-sensitive Reference.Digest is still
// used to detect drift within this run.
func (req Request) subject(ref *native.Reference, r *Report) string {
	parts := []string{"go4t-native-v1", req.Tool, req.Function, filepath.Base(req.Input), digest(req.Source),
		r.upstreamDigest, digest(req.Domain), strconv.FormatBool(req.AutoPlan),
		strconv.FormatUint(req.Limit, 10), req.Timeout.String()}
	for i, name := range ref.SourceNames {
		parts = append(parts, "go:"+name, string(ref.SourceHashes[i][:]))
	}
	for _, name := range sortedKeys(ref.Build) {
		switch name {
		case "GOMOD", "GOWORK", "GOROOT": // module and workspace content digests are separate keys
			continue
		}
		parts = append(parts, "build:"+name, ref.Build[name])
	}
	for _, name := range sortedKeys(r.Digests) {
		parts = append(parts, "output:"+name, r.Digests[name])
	}
	return contract.Fingerprint(parts...)
}

func sortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// RecheckInputs complements extract.RecheckNative at the publication gate.
func (r *Report) RecheckInputs(req Request, domainPath string) error {
	for _, file := range []struct {
		path string
		data []byte
	}{{req.Input, req.Source}, {domainPath, req.Domain}} {
		if file.path == "" {
			continue
		}
		data, err := os.ReadFile(file.path)
		if err != nil {
			return err
		}
		if !bytes.Equal(data, file.data) {
			return fmt.Errorf("verification input changed: %s", file.path)
		}
	}
	if r.upstreamPath != "" {
		name, err := filepath.EvalSymlinks(r.upstreamPath)
		if err != nil || name != r.upstreamPath {
			return fmt.Errorf("upstream stage path changed: %s", r.upstreamPath)
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		if digest(data) != r.upstreamDigest {
			return fmt.Errorf("upstream stage changed: %s", name)
		}
	}
	return nil
}
