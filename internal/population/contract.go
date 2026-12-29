// Package population binds finite population diagnostics and structural
// certificates to the same resolved, immutable transition template.
package population

import (
	"errors"
	"time"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/types"
	engine "github.com/reoring/go4t/verify/population"
)

var ErrUnsupported = errors.New("unsupported population model")
var ErrBound = errors.New("population budget exhausted")

type Domain struct {
	Name        string   `json:"name"`
	Kind        string   `json:"kind"` // bool, record, enum
	Constructor string   `json:"constructor,omitempty"`
	Fields      []string `json:"fields,omitempty"`
	Variants    []string `json:"variants,omitempty"`
}

func (d Domain) Count() int {
	switch d.Kind {
	case "bool":
		return 2
	case "record":
		return 1 << len(d.Fields)
	default:
		return len(d.Variants)
	}
}

type Predicate struct {
	Name  string `json:"name"`
	Arity int    `json:"arity"`
}

type Model struct {
	Name   string      `json:"name"`
	Shared Domain      `json:"shared"`
	Worker Domain      `json:"participant"`
	Events []string    `json:"events"`
	Step   string      `json:"transition"`
	Global string      `json:"global,omitempty"`
	Local  string      `json:"local,omitempty"`
	Pair   string      `json:"pair,omitempty"`
	Effect string      `json:"effect,omitempty"`
	Extra  []Predicate `json:"candidates,omitempty"`
}

type System struct {
	Model
	Package   string
	Modules   []*ast.Module
	Program   *types.Program
	Subject   string
	ProofFile string
}

type Request struct {
	Files      map[string][]byte
	Name, Tool string
	Candidates []string
	Automatic  bool
	Pairs      uint64
	States     int
	Timeout    time.Duration
}

// Exactly one operation is requested per diagnostic execution. For selection
// Pool contains the complete ordered pool. Diagnostics never generate proofs.
type Operation struct {
	Search *engine.Search  `json:"search,omitempty"`
	Pool   []engine.Helper `json:"pool,omitempty"`
	Pairs  uint64          `json:"pairs,omitempty"`
}

type Diagnostic struct {
	Search    *engine.Result    `json:"search,omitempty"`
	Selection *engine.Selection `json:"selection,omitempty"`
}

type Certificate struct {
	Source   []byte   `json:"-"`
	Laws     []string `json:"laws"`
	Branches int      `json:"branches"`
	Checks   int      `json:"checks"`
}
