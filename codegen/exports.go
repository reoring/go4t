package codegen

import "fmt"

// GeneratedPackage pairs emitted Go files with their public, typed mirror ABI.
type GeneratedPackage struct {
	Sources map[string][]byte
	Exports ExportTable
}

// ExportTable uses source function names and exported Go type names as keys.
// Record fields and variants retain declaration order.
type ExportTable struct {
	Functions map[string]string
	Records   map[string][]ExportField
	Variants  map[string][]ExportVariant
}

// Function resolves an original go4t name first, then an explicit Go export
// with the usual first-letter capitalization. Never guess an Fn suffix.
func (t ExportTable) Function(name string) (string, error) {
	if fn, ok := t.Functions[name]; ok {
		return fn, nil
	}
	goName := exported(name)
	for _, fn := range t.Functions {
		if fn == goName {
			return fn, nil
		}
	}
	return "", fmt.Errorf("no exported go4t function %q", name)
}

type ExportField struct {
	Name string
	Type string // Go spelling
}

type ExportVariant struct {
	Name   string // exported Go constant or constructor type
	Source string // original go4t constructor name
	Enum   bool   // a constant, not a struct
}
