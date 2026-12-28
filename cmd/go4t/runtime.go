package main

import (
	"os"
	"os/exec"
	"path/filepath"
)

func inputDirectory(inputs []string) (string, error) {
	base := "."
	if len(inputs) != 0 {
		base = inputs[0]
		if info, err := os.Stat(base); err != nil || !info.IsDir() {
			base = filepath.Dir(base)
		}
	}
	return filepath.Abs(base)
}

func buildModuleRoot(base string) string {
	root, err := moduleRoot(base)
	if err != nil {
		return ""
	}
	command := exec.Command("go", "list", "-m", "github.com/reoring/go4t")
	command.Dir = root
	if err := command.Run(); err != nil {
		return ""
	}
	return root
}

// retainBuildSources keeps standalone build output beside the input while
// compiling it in the temporary runtime module. Go bindings are generated in
// that module so their import paths remain resolvable during compilation.
func retainBuildSources(output string, sources, shims map[string][]byte) error {
	if err := os.MkdirAll(output, 0o755); err != nil {
		return err
	}
	if err := emitModules(output, sources); err != nil {
		return err
	}
	return writeShims(output, shims)
}
