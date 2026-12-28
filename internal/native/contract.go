// Package native holds the immutable handoff between Go binding, finite
// synthesis, native emission and the two independent comparison engines.
package native

import (
	"crypto/sha256"
	"encoding/json"
	"go/ast"
	"go/token"
	"go/types"

	gt "github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/verify"
)

// Reference is a purity-checked function in a single build selection. Path is
// the absolute filename containing Decl; Imports uses that file's local names.
type Reference struct {
	Dir, Path, Name string
	Package         *types.Package
	Fset            *token.FileSet
	Decl            *ast.FuncDecl
	Files           []*ast.File
	Info            *types.Info
	Imports         map[string]*types.Package
	Input, Output   types.Type
	IntBits         int
	Build           map[string]string
	Digest          string
	SourceNames     []string
	SourceHashes    [][sha256.Size]byte
}

// Expr starts as one source expression and is canonicalized by binding.
// From denotes the preceding stage's Bool result, never an executable string.
type Expr struct {
	Text string
	Pos  gt.Pos
	From bool
}

// Stage is keyed by Alias (the target name for the entry). Axes, Facts and
// the positional Boolean parameters of a native core share declaration order.
// Root is the ordinary decision expression reparsed from checked Source.
type Stage struct {
	Alias, Target, Record, Result string
	Axes                          []string
	Outcomes                      []string
	Source                        []byte
	Root                          gt.Expr
	Facts                         []Expr
}

// Comparison describes one literal or field equality in an input projection.
// Paths are x or x.field. Exactly one of Right and Literal is populated.
type Comparison struct {
	Left, Right string
	Literal     json.RawMessage
}

// Plan has one or two topologically ordered stages. Only the last maps to
// native results. InputType and OutputType are Go spellings using Imports
// (alias -> import path); all expressions use the canonical raw binder x.
type Plan struct {
	Ref                   *Reference
	Stages                []Stage
	Yields                map[string]Expr
	Imports               map[string]string
	InputType, OutputType string
	Unused                []string
	Comparisons           []Comparison
	Projection            []contract.Projection
	ProbeImports          map[string]string
}

// Axis describes the raw Go domain, not a stage's projected Boolean values.
type Axis struct {
	Path   string            `json:"path"`
	Values []json.RawMessage `json:"values"`
}

type Domain struct {
	Axes     []Axis `json:"axes"`
	Expected uint64 `json:"expected"`
}

// Candidate.Cores names package-local functions in Source. Each takes one
// bool per stage axis, returning bool or the constructor spelling as a string.
type Candidate struct {
	Source []byte
	Cores  []string
}

// RawEvidence counts distinct finite rows reached by the raw executions.
// On a mismatch Facts includes every stage's projected named inputs.
type RawEvidence struct {
	verify.Report
	Covered    map[string]uint64           `json:"covered,omitempty"`
	Facts      map[string]map[string]bool  `json:"facts,omitempty"`
	Projection []contract.ProjectionResult `json:"projection,omitempty"`
}
