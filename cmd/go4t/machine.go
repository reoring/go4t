package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/reoring/go4t/internal/recipe"
	"github.com/reoring/go4t/modules"
)

const machineUsage = "go4t controller FILE.gt --machine-binding BINDING.json -o NEW_DIR"

func generateMachine(input, binding, dir string) error {
	if err := freshOutput("controller", dir); err != nil {
		return err
	}
	source, err := os.ReadFile(input)
	if err != nil {
		return err
	}
	mapping, err := os.ReadFile(binding)
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		return err
	}
	root, err := moduleRoot(cwd)
	if err != nil {
		return err
	}
	stage := func(staging string) error {
		parent, err := filepath.Abs(filepath.Dir(staging))
		if err != nil {
			return err
		}
		parent, err = filepath.EvalSymlinks(parent)
		if err != nil {
			return err
		}
		dest, err := moduleRoot(parent)
		if err != nil {
			return err
		}
		if dest != root {
			return fmt.Errorf("controller: expected output in the invoking Go module %s", root)
		}
		// The probe compiles under the temporary basename, not the
		// destination. Check the path that consumers will actually import.
		rel, err := filepath.Rel(root, filepath.Join(parent, filepath.Base(filepath.Clean(dir)), "operator"))
		if err != nil {
			return err
		}
		path := filepath.ToSlash(rel)
		if !modules.ValidModulePath(path) || strings.Contains(path, "...") || strings.Contains("/"+path, "/vendor/") || strings.Contains(path, "./") {
			return fmt.Errorf("controller: invalid Go import path %q", path)
		}
		return recipe.GenerateMachine(context.Background(), source, mapping, staging)
	}
	recheck := func() error {
		for _, file := range []struct {
			path string
			data []byte
		}{{input, source}, {binding, mapping}} {
			current, err := os.ReadFile(file.path)
			if err != nil {
				return err
			}
			if !bytes.Equal(current, file.data) {
				return fmt.Errorf("controller: %s changed during generation", file.path)
			}
		}
		return nil
	}
	if err := stageReview("controller", dir, stage, recheck); err != nil {
		return fmt.Errorf("controller: %s with %s: %w", input, binding, err)
	}
	fmt.Fprintf(os.Stderr, "SYNTHESIZED history operator in %s\n", dir)
	return nil
}
