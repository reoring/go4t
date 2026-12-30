// Package symbolic binds predicate abstraction search to ordinary go4t laws.
package symbolic

import (
	"context"
	"errors"
	"fmt"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
	v "github.com/reoring/go4t/verify/symbolic"
)

var ErrUnsupported = errors.New("unsupported symbolic profile")

// Expr nodes are immutable, interned within a Model only. Op is field, const,
// !, &&, ||, ==, !=, <, <=, >, >=, +, -, *, or ite (A?B:C). Negation of an
// integer is 0-x. Type is Bool, Int or an enum's source type name. N holds
// field index or scalar literal; Bool is 0/1 and enums are zero-based.
type Expr struct {
	Op, Type string
	N        int64
	A, B, C  *Expr
}

type Field struct{ Name, Type string }

type Model struct {
	Modules                         []*ast.Module // unqualified original input
	Program                         *types.Program
	Package, Constructor, ProofFile string
	Target, Allowed, Subject        string // source names; empty Allowed means total
	Fields                          []Field
	Enums                           map[string][]string // source type -> source constructors
	Events                          []string            // source order
	Initial                         []int64
	Safe                            *Expr
	Permit                          []*Expr   // one Bool per event
	Next                            [][]*Expr // per event per field, simultaneous update; identities explicit
	Hints                           []*Expr   // requested --predicate bodies
	nodes                           map[Expr]*Expr
}

func (m *Model) node(x Expr) *Expr {
	if m.nodes == nil {
		m.nodes = make(map[Expr]*Expr)
	}
	if p := m.nodes[x]; p != nil {
		return p
	}
	m.nodes[x] = &x
	return &x
}
func (m *Model) field(i int) *Expr {
	return m.node(Expr{Op: "field", Type: m.Fields[i].Type, N: int64(i)})
}
func (m *Model) literal(typ string, n int64) *Expr { return m.node(Expr{Op: "const", Type: typ, N: n}) }
func (m *Model) boolean(b bool) *Expr {
	if b {
		return m.literal("Bool", 1)
	}
	return m.literal("Bool", 0)
}
func (m *Model) op(op, typ string, a, b, c *Expr) *Expr {
	return m.node(Expr{Op: op, Type: typ, A: a, B: b, C: c})
}

// Value uses wrapping signed arithmetic. Used only by discovery, never as
// evidence for a reachable failure. Replay executes the emitted Go model.
func (x *Expr) Value(state []int64) int64 {
	truth := func(b bool) int64 {
		if b {
			return 1
		}
		return 0
	}
	switch x.Op {
	case "field":
		return state[x.N]
	case "const":
		return x.N
	}
	a := x.A.Value(state)
	switch x.Op {
	case "!":
		return truth(a == 0)
	case "&&":
		return truth(a != 0 && x.B.Value(state) != 0)
	case "||":
		return truth(a != 0 || x.B.Value(state) != 0)
	case "ite":
		if a != 0 {
			return x.B.Value(state)
		}
		return x.C.Value(state)
	}
	b := x.B.Value(state)
	switch x.Op {
	case "==":
		return truth(a == b)
	case "!=":
		return truth(a != b)
	case "<":
		return truth(a < b)
	case "<=":
		return truth(a <= b)
	case ">":
		return truth(a > b)
	case ">=":
		return truth(a >= b)
	case "+":
		return a + b
	case "-":
		return a - b
	case "*":
		return a * b
	}
	panic("invalid symbolic operator: " + x.Op)
}

// Active predicates have a stable position; the first is always !Safe.
type Predicate struct {
	Expr   *Expr
	Origin string
}

func project(active []Predicate, state []int64) (b uint64) {
	for i, p := range active {
		if p.Expr.Value(state) != 0 {
			b |= 1 << i
		}
	}
	return b
}

type Request struct {
	Files                          map[string][]byte
	Tool, Target, Allowed, Backend string
	Predicates                     []string
	Limits                         v.Limits
	RequireSimulation              bool
}

// Replay is private: no raw state data in public diagnostics. States includes
// the initial state. Unsafe is the first failing state index or -1; Refused
// is the first denied event index or -1. Neither is an abstract path ID.
type Replay struct {
	States          [][]int64
	Unsafe, Refused int
}
type Replayer interface {
	Run(context.Context, []int) (Replay, error)
	Close()
}

// Proof evidence binds the checked declarations to a fixed subject. Region
// is an expression on the binder s including the target itself. Source is
// carried separately in the review, never taken from discovery JSON.
type Proof struct {
	Backend      string `json:"backend"`
	SMTUsed      bool   `json:"smt_used"`
	Base         string `json:"base"`
	Preservation string `json:"preservation"`
	Consequence  string `json:"consequence"`
	Region       string `json:"region"`
	Branches     int    `json:"branches"`
	Reason       string `json:"reason,omitempty"`
	Source       []byte `json:"-"`
}

func (p Proof) Complete() bool {
	return p.Base == "PROVED" && p.Preservation == "PROVED" && p.Consequence == "PROVED" && len(p.Source) > 0
}

type Simulation struct {
	Verdict verify.Verdict `json:"verdict,omitempty"`
	Reason  string         `json:"reason,omitempty"`
	// Only certified simulation inputs may accompany a proof. Predicate
	// expressions use the same canonical binder s as Proof.Region.
	Predicates []string `json:"predicates,omitempty"`
	Graph      *v.Graph `json:"graph,omitempty"`
	Tactics    string   `json:"tactics,omitempty"`
}

func cut(reason string) error { return fmt.Errorf("%w: %s", v.ErrLimit, reason) }
