// Package discovery describes observations on wrapping-int64 transition systems.
// Candidates are not certificates. A claim is interpreted in a fixed schema.
package discovery

import (
	"context"
	"errors"
	"time"
)

const (
	Conservation = "conservation"
	Affine       = "affine"
	Guarded      = "guarded"
	Modular      = "modular"
	Balance      = "balance"
)

type Term struct {
	Field       int   `json:"field"`
	Coefficient int64 `json:"coefficient"`
}

// Literal compares a Bool or enum with its schema ordinal.
type Literal struct {
	Field int   `json:"field"`
	Value int64 `json:"value"`
}

type Law struct {
	Kind  string    `json:"kind"`
	Terms []Term    `json:"terms"`
	Level int64     `json:"level"`
	Guard []Literal `json:"guard,omitempty"`
	Flow  []int64   `json:"flow,omitempty"` // Balance only, in event order
}

func (l Law) Measure(s []int64) (z int64) {
	for _, t := range l.Terms {
		z += s[t.Field] * t.Coefficient
	}
	return
}
func (l Law) Active(s []int64) bool {
	for _, g := range l.Guard {
		if s[g.Field] != g.Value {
			return false
		}
	}
	return true
}

type Field struct {
	Name string `json:"name"`
	Type string `json:"type"`
}
type Schema struct {
	Fields  []Field             `json:"fields"`
	Enums   map[string][]string `json:"enums,omitempty"`
	Events  []string            `json:"events"`
	Allowed string              `json:"allowed,omitempty"`
	Permit  string              `json:"permit_sha256,omitempty"`
}

type Selection struct {
	Version int    `json:"version"`
	Schema  Schema `json:"schema"`
	Laws    []Law  `json:"laws"`
}

type Limits struct {
	Candidates int           `json:"candidates"`
	Proofs     int           `json:"proofs"`
	Guards     int           `json:"guards"`
	Terms      int           `json:"max_terms"`
	Bound      int           `json:"coefficient_bound"`
	Steps      int           `json:"replay_steps"`
	Timeout    time.Duration `json:"timeout_ns"`
}

func DefaultLimits() Limits { return Limits{4096, 256, 256, 6, 3, 100000, 30 * time.Second} }

var ErrLimit = errors.New("discovery budget exhausted")

type Work struct {
	Limits     Limits `json:"limits"`
	Candidates int    `json:"candidates"`
	Proofs     int    `json:"proof_attempts"`
	Guards     int    `json:"guards"`
	Steps      int    `json:"replay_steps"`
	Samples    int    `json:"samples"`
	Rank       int    `json:"matrix_rank"`
	Rows       int    `json:"matrix_rows"`
	Columns    int    `json:"matrix_columns"`
}

func (w *Work) Candidate(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if w.Candidates >= w.Limits.Candidates {
		return ErrLimit
	}
	w.Candidates++
	return nil
}
func (w *Work) Proof(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if w.Proofs >= w.Limits.Proofs {
		return ErrLimit
	}
	w.Proofs++
	return nil
}

// Directions visits sparse directions by increasing support, once up to sign.
// The callback borrows the slice. No even factors are cancelled.
func Directions(ctx context.Context, w *Work, fields []int, minTerms, bound int, visit func([]Term) error) error {
	var terms []Term
	var walk func(int, int) error
	walk = func(from, left int) error {
		if left == 0 {
			if err := w.Candidate(ctx); err != nil {
				return err
			}
			return visit(terms)
		}
		for i := from; i <= len(fields)-left; i++ {
			for a := 1; a <= bound; a++ {
				for sign := 1; sign >= -1; sign -= 2 {
					if sign < 0 && len(terms) == 0 {
						continue
					}
					terms = append(terms, Term{fields[i], int64(sign * a)})
					if err := walk(i+1, left-1); err != nil {
						return err
					}
					terms = terms[:len(terms)-1]
				}
			}
		}
		return nil
	}
	for k := minTerms; k <= min(w.Limits.Terms, len(fields)); k++ {
		if err := walk(0, k); err != nil {
			return err
		}
	}
	return nil
}
