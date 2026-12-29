package population

import (
	"fmt"
	"strings"

	engine "github.com/reoring/go4t/verify/population"
)

var errCandidateLimit = fmt.Errorf("%w: candidate limit exceeded (maximum %d)", ErrBound, engine.MaxCandidates)

func factCount(d Domain) int {
	switch d.Kind {
	case "bool":
		return 1
	case "record":
		return len(d.Fields)
	default:
		if len(d.Variants) == 1 {
			return 0 // The sole constructor is always true.
		}
		return len(d.Variants)
	}
}

// pool preserves request order for named helpers and declaration order for
// projections. Count the whole vocabulary before allocating any templates.
func pool(s *System, auto bool) ([]engine.Helper, error) {
	var shared, worker int
	if auto {
		shared, worker = factCount(s.Shared), factCount(s.Worker)
	}
	if len(s.Extra) > engine.MaxCandidates || shared > engine.MaxCandidates || worker > engine.MaxCandidates {
		return nil, errCandidateLimit
	}
	n := shared + worker
	size := len(s.Extra) + n*(n-1) + n*(n-1)*(n-2)/2 + worker*shared
	if size > engine.MaxCandidates {
		return nil, errCandidateLimit
	}
	out := make([]engine.Helper, 0, size)
	for _, p := range s.Extra {
		out = append(out, engine.Helper{ID: p.Name, Function: p.Name, Arity: p.Arity})
	}
	if size == len(out) {
		return out, nil
	}
	facts := make([]engine.Atom, 0, n)
	for arg, count := range [...]int{shared, worker} {
		d := &s.Shared
		if arg == 1 {
			d = &s.Worker
		}
		for i := range count {
			a := engine.Atom{Argument: arg, Index: i}
			switch d.Kind {
			case "record":
				a.Name = d.Fields[i]
			case "enum":
				a.Name, a.Enum = d.Variants[i], true
			}
			facts = append(facts, a)
		}
	}
	add := func(then engine.Atom, premises ...engine.Atom) {
		var id strings.Builder
		write := func(a engine.Atom) {
			id.WriteByte("gab"[a.Argument])
			if a.Name != "" {
				id.WriteByte('.')
				id.WriteString(a.Name)
			}
		}
		arity := then.Argument
		for i, a := range premises {
			if i > 0 {
				id.WriteString(" && ")
			}
			write(a)
			arity = max(arity, a.Argument)
		}
		id.WriteString(" => ")
		write(then)
		out = append(out, engine.Helper{ID: id.String(), Arity: arity, If: premises, Then: then})
	}
	for i, a := range facts {
		for j, b := range facts {
			if i != j {
				add(b, a)
			}
		}
	}
	for i, a := range facts {
		for j := i + 1; j < len(facts); j++ {
			for k, c := range facts {
				if k != i && k != j {
					add(c, a, facts[j])
				}
			}
		}
	}
	// Two distinct positions may have exactly the same positive fact.
	for _, a := range facts[shared:] {
		b := a
		b.Argument = 2
		for _, g := range facts[:shared] {
			add(g, a, b)
		}
	}
	return out, nil
}
