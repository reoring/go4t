package induction

import "fmt"

var errCandidateLimit = fmt.Errorf("candidate limit exceeded (maximum %d)", MaxCandidates)

// Pool takes resolved, distinct names in source order. Explicit candidates
// precede the automatic templates, with shorter antecedents first.
func Pool(explicit, fields []string, automatic bool) ([]Candidate, error) {
	if len(explicit) > MaxCandidates {
		return nil, errCandidateLimit
	}
	size := len(explicit)
	if automatic {
		n := len(fields)
		// The unary implications alone exceed the cap for larger n. Check
		// this before multiplying, even when the field slice is very large.
		if n > MaxCandidates {
			return nil, errCandidateLimit
		}
		size += n*(n-1) + n*(n-1)*(n-2)/2
		if size > MaxCandidates {
			return nil, errCandidateLimit
		}
	}
	pool := make([]Candidate, 0, size)
	for _, name := range explicit {
		pool = append(pool, Candidate{ID: name, Function: name})
	}
	if !automatic {
		return pool, nil
	}
	for i, a := range fields {
		for j, b := range fields {
			if i != j {
				pool = append(pool, Candidate{ID: a + " => " + b, If: []string{a}, Then: b})
			}
		}
	}
	for i, a := range fields {
		for j := i + 1; j < len(fields); j++ {
			b := fields[j]
			for k, c := range fields {
				if k != i && k != j {
					pool = append(pool, Candidate{ID: a + " && " + b + " => " + c, If: []string{a, b}, Then: c})
				}
			}
		}
	}
	return pool, nil
}
