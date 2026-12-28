package main

import (
	"errors"
	"flag"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/contract"
)

// Hash the loader's ordered source closure, including the prelude and edges.
// Module indices preserve resolution without including the checkout root.
func modelDigest(modules []*ast.Module) (string, error) {
	indices := make(map[string]string, len(modules))
	for i, m := range modules {
		indices[m.Path] = strconv.Itoa(i)
	}
	var parts []string
	for i, m := range modules {
		if strings.HasPrefix(m.ImportPath, "go:") {
			return "", errors.New("explore: cannot attribute external Go imports in a model contract")
		}
		parts = append(parts, "module", strconv.Itoa(i), m.ImportPath, m.Name)
		for _, file := range m.Files {
			parts = append(parts, "file", filepath.Base(file.Name), file.Source)
			for _, dep := range file.Imports {
				target, ok := indices[dep.Resolved]
				if !ok {
					return "", errors.New("explore: unresolved model dependency")
				}
				parts = append(parts, "import", dep.Path, target)
			}
		}
	}
	return contract.Fingerprint(parts...), nil
}

type contractOptions struct {
	path     string
	receipts []string
}

func (o *contractOptions) register(f *flag.FlagSet) {
	f.Func("contract", "verification contract JSON", func(s string) error {
		if s == "" || o.path != "" {
			return errors.New("expected a single nonempty --contract path")
		}
		o.path = s
		return nil
	})
	f.Func("receipt", "observation receipt JSON (repeatable)", func(s string) error {
		if s == "" {
			return errors.New("empty --receipt path")
		}
		o.receipts = append(o.receipts, s)
		return nil
	})
}

func (o contractOptions) load(target, scope string) (*contract.Input, string, error) {
	if o.path == "" {
		if len(o.receipts) != 0 {
			return nil, "", errors.New("--receipt requires --contract")
		}
		return nil, "", nil
	}
	in, err := contract.Load(o.path, o.receipts, target, scope)
	if err != nil {
		return nil, "", err
	}
	tool, err := bindingBinaryIdentity()
	return in, tool, err
}

// Receipts can be produced by another process. Recheck artifact hashes as
// well as contract bytes immediately before publication.
func (o contractOptions) recheck(in *contract.Input, scope string) error {
	fresh, err := contract.Load(o.path, o.receipts, in.Target, scope)
	if err != nil {
		return err
	}
	if fresh.Digest != in.Digest || !slices.Equal(fresh.Receipts, in.Receipts) {
		return errors.New("verification contract or receipts changed during verification")
	}
	return nil
}
