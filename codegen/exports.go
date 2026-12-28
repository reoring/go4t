package codegen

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

type ExportField struct {
	Name string
	Type string // Go spelling
}

type ExportVariant struct {
	Name string // exported Go constant or constructor type
	Enum bool   // a constant, not a struct
}
