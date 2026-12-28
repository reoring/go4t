// Package freshness connects Go observation order to go4t stability laws.
// Bindings are trusted summaries, not inferred specifications of foreign calls.
package freshness

import (
	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/types"
)

// Fact is signed: a proof about P says nothing about !P.
type Fact struct {
	Name    string `json:"name"`
	Negated bool   `json:"negated,omitempty"`
}

func (f Fact) String() string {
	if f.Negated {
		return "!" + f.Name
	}
	return f.Name
}

type Obligation struct {
	Fact  Fact   `json:"fact"`
	Under string `json:"under"`
}

// Observation names the World predicate returned by a Go Boolean call.
// When Clock is set the observation dates from its clock argument, not the
// later evaluation of that predicate.
type Observation struct {
	Fact  string
	Clock string
}

type Bindings struct {
	Observe   map[string]Observation
	Interfere map[string]string
	Require   map[string][]Fact
	Pure      map[string]bool
}

type Policy struct {
	Source string // ordinary single-file go4t source, directives are comments
	Stable []Obligation
	Bindings

	// types.Check copies named modules. Keep the input syntax for adding
	// claims, and the unmodified checked policy for executable witnesses.
	modules []*ast.Module
	program *types.Program
	sigs    signatures
}

type Site struct {
	Call string `json:"call"`
	At   string `json:"at"` // file:line:column
}

type Change struct {
	Site
	Under string `json:"under"`
}

// Use is one requirement along one abstract Go execution path. A nil
// Established means the path lacks a guard that establishes this polarity.
type Use struct {
	Fact        Fact     `json:"fact"`
	Established *Site    `json:"established,omitempty"`
	Changes     []Change `json:"interference,omitempty"`
	Consumed    Site     `json:"consumed"`
}
