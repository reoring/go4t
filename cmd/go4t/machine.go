package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/reoring/go4t/internal/recipe"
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
	root, err := machineModule(cwd)
	if err != nil {
		return err
	}
	stage := func(staging string) error {
		dest, err := machineModule(staging)
		if err != nil {
			return err
		}
		if dest != root {
			return fmt.Errorf("controller: expected output in the invoking Go module %s", root)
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

func machineModule(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	return moduleRoot(resolved)
}
