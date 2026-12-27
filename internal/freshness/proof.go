package freshness

import (
	"fmt"
	"strings"
)

// Prove checks one step of stability. A failed proof is not by itself a
// counterexample; return the actual law and the checker's diagnostic.
func Prove(p *Policy, o Obligation) (string, error) {
	// Obligations can also come from Go analysis. Only interpolate single
	// public identifiers; private binders cannot capture either function.
	if mirrorName(o.Fact.Name) == "" || mirrorName(o.Under) == "" {
		return "", fmt.Errorf("invalid stability obligation: %q under %q", o.Fact, o.Under)
	}
	name := "_go4tStable"
	for strings.Contains(p.Source, name) {
		name += "_"
	}
	// Assume the signed fact first, so the checker can replay the relation
	// under it when splitting a Boolean field of the next World.
	law := fmt.Sprintf(`law %s(_old World, _next World)
  requires %s(_old)
  requires %s(_old, _next)
{
  %s(_next) == %t
} proof { auto }
`, name, o.Fact, o.Under, o.Fact.Name, !o.Fact.Negated)
	_, sigs, err := checkSource(p.Source + "\n" + law)
	if err != nil {
		return law, err
	}
	return law, sigs.obligation(o)
}
