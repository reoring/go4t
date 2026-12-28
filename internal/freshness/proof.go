package freshness

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

// Prove checks one step of stability. A failed proof is not by itself a
// counterexample; return the actual law and the checker's diagnostic.
func Prove(p *Policy, o Obligation) (string, error) {
	r := p.prove([]Obligation{o})[o]
	return r.law, r.err
}

type proof struct {
	law string
	err error
}

// Use one private file per claim in the policy module. Its identity keeps
// diagnostics separate, while the returned text always stands alone after
// the original source, even when that source ends in a line comment.
func (p *Policy) prove(obligations []Obligation) map[Obligation]*proof {
	name := "_go4tStable"
	for strings.Contains(p.Source, name) {
		name += "_"
	}
	mods := slices.Clone(p.modules)
	entry := *mods[len(mods)-1]
	mods[len(mods)-1] = &entry
	entry.Files = slices.Clip(entry.Files)
	results := make(map[Obligation]*proof, len(obligations))
	claims := make(map[string]*proof, len(obligations))
	for i, o := range obligations {
		if results[o] != nil {
			continue
		}
		r := new(proof)
		results[o] = r
		// Only interpolate public identifiers. Neither private binder can
		// capture a predicate or relation supplied by Go analysis.
		if mirrorName(o.Fact.Name) == "" || mirrorName(o.Under) == "" {
			r.err = fmt.Errorf("invalid stability obligation: %q under %q", o.Fact, o.Under)
			continue
		}
		// Assume the signed fact first, so the checker can replay the relation
		// under it when splitting a Boolean field of the next World.
		r.law = fmt.Sprintf(`law %s(_old World, _next World)
  requires %s(_old)
  requires %s(_old, _next)
{
  %s(_next) == %t
} proof { auto }
`, name, o.Fact, o.Under, o.Fact.Name, !o.Fact.Negated)
		if r.err = p.sigs.obligation(o); r.err != nil {
			continue
		}
		file, err := parser.Parse("package " + entry.Name + "\n" + r.law)
		if err != nil {
			r.err = err
			continue
		}
		id := name + strconv.Itoa(i)
		file.Name = id
		file.Decls[0].(*ast.LawDecl).Name = id
		file.Decls[1].(*ast.ProofDecl).Name = id
		claims[id] = r
		entry.Files = append(entry.Files, file)
	}
	if len(claims) == 0 {
		return results
	}
	// The synthetic package header occupies the line preceding the law.
	// Restore standalone positions without duplicating the policy per file.
	offset := strings.Count(p.Source, "\n")
	record := func(d *types.Error) bool {
		r := claims[d.File]
		if r == nil {
			return false
		}
		d.File = entry.Files[0].Name
		d.Pos.Line += offset
		d.End.Line += offset
		r.err = d
		return true
	}
	if err := checkClaims(mods, name, record); err != nil {
		// A shared source error invalidates every claim, never just the first.
		for _, r := range claims {
			if r.err == nil {
				r.err = err
			}
		}
	}
	return results
}

func checkClaims(mods []*ast.Module, name string, record func(*types.Error) bool) error {
	entry := mods[len(mods)-1]
	for len(entry.Files) > 1 {
		program, err := types.Check(mods)
		if err != nil {
			// The type checker stops at its first error. Remove only the
			// offending claim; it cannot be a dependency of another file.
			d, ok := err.(*types.Error)
			if !ok {
				return err
			}
			i := slices.IndexFunc(entry.Files, func(f *ast.File) bool { return f.Name == d.File })
			if i < 1 || !record(d) {
				return err
			}
			entry.Files = slices.Delete(entry.Files, i, i+1)
			continue
		}
		independent := make(map[string]bool, len(entry.Files)-1)
		for _, f := range program.Modules[len(mods)-1].Files[1:] {
			id := f.Decls[0].(*ast.LawDecl).Name
			independent[id] = true
			program.ModuleNames[id] = name
		}
		for _, d := range laws.CheckIndependent(program, independent) {
			if !record(d) {
				return d
			}
		}
		break
	}
	return nil
}
