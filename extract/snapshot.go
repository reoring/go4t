package extract

import (
	"fmt"

	"github.com/reoring/go4t/internal/gosource"
)

// Session shares Go source snapshots within one command with fixed build
// settings. Its zero value is ready for use. Start a new session for a new run.
type Session struct {
	selected gosource.Selector
	sources  map[string]*snapshot // absolute directory, not import path
}

type snapshot struct {
	syntax   *gosource.Syntax
	parseErr error
	typed    *Package
	typeErr  error
}

// Select returns read-only build metadata without parsing or checking bodies.
func (s *Session) Select(path string) (gosource.Package, error) {
	if s.selected == nil {
		s.selected = make(gosource.Selector)
	}
	return s.selected.Select(path)
}

func (s *Session) source(path string) (*snapshot, error) {
	// Always validate an explicit filename, even if a sibling was loaded.
	listed, err := s.Select(path)
	if err != nil {
		return nil, err
	}
	if cached := s.sources[listed.Dir]; cached != nil {
		return cached, cached.parseErr
	}
	if s.sources == nil {
		s.sources = make(map[string]*snapshot)
	}
	src := new(snapshot)
	src.syntax, src.parseErr = listed.Parse()
	s.sources[listed.Dir] = src
	return src, src.parseErr
}

// Roots discovers candidates without requiring types or dependency exports.
// Set annotatedOnly to restrict discovery to //go4t:verify declarations.
func (s *Session) Roots(path string, annotatedOnly bool) ([]string, error) {
	src, err := s.source(path)
	if err != nil {
		return nil, err
	}
	return src.syntax.Roots(annotatedOnly)
}

// Load type-checks the same syntax used for discovery, once per directory.
func (s *Session) Load(path string) (*Package, error) {
	src, err := s.source(path)
	if err != nil {
		return nil, err
	}
	if src.typed == nil && src.typeErr == nil {
		src.typed, src.typeErr = typeCheck(path, src.syntax)
	}
	return src.typed, src.typeErr
}

// Functions extracts roots together with one set of private helpers.
func (s *Package) Functions(names []string) ([]byte, error) {
	if len(names) == 0 {
		return nil, fmt.Errorf("extract: at least one function is required")
	}
	return s.extract(names, true)
}
