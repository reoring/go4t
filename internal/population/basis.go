package population

import (
	"fmt"
	"strings"

	engine "github.com/reoring/go4t/verify/population"
)

// The template reserves its own namespace. Keep all user-supplied calls in
// these adapters so no proof binder can capture a model declaration.
func basis(s *System, selected []engine.Helper) string {
	var b strings.Builder
	fmt.Fprintf(&b, `package %s
alias Pop9G = %s
alias Pop9W = %s
func _pop9G0() Pop9G { initialShared() }
func _pop9W0() Pop9W { initialWorker() }
// Keep a symbolic event neutral until the lifting proof names the output
// tuple. The sole arm applies the same transition to every constructor.
func _pop9Step(_pop9g Pop9G, _pop9a Pop9W, _pop9e Event) (Pop9G, Pop9W) {
  match _pop9e { %s => %s(_pop9g, _pop9a, _pop9e) }
}
`, s.Package, s.Shared.Name, s.Worker.Name, strings.Join(s.Events, " | "), s.Step)
	params := []string{"_pop9g Pop9G", "_pop9a Pop9W", "_pop9b Pop9W"}
	args := []string{"_pop9g", "_pop9a", "_pop9b"}
	for arity, predicate := range []string{s.Global, s.Local, s.Pair} {
		fmt.Fprintf(&b, "func _pop9P%d(%s) Bool { ", arity, strings.Join(params[:arity+1], ", "))
		var terms []string
		if predicate != "" {
			terms = append(terms, predicate+"("+strings.Join(args[:arity+1], ", ")+")")
		}
		for _, h := range selected {
			if h.Arity != arity {
				continue
			}
			if h.Function != "" {
				terms = append(terms, h.Function+"("+strings.Join(args[:arity+1], ", ")+")")
				continue
			}
			atom := func(a engine.Atom) string {
				v := args[a.Argument]
				if a.Enum {
					return "(match " + v + " { " + a.Name + " => true; _ => false })"
				}
				if a.Name != "" {
					return v + "." + a.Name
				}
				return v
			}
			var clause strings.Builder
			clause.WriteByte('(')
			for _, a := range h.If {
				fmt.Fprintf(&clause, "!%s || ", atom(a))
			}
			clause.WriteString(atom(h.Then) + ")")
			terms = append(terms, clause.String())
		}
		if len(terms) == 0 {
			terms = append(terms, "true")
		}
		b.WriteString(strings.Join(terms, " && ") + " }\n")
	}
	effect := "true"
	if s.Effect != "" {
		effect = s.Effect + "(_pop9g, _pop9a, _pop9e)"
	}
	fmt.Fprintf(&b, "func _pop9Effect(_pop9g Pop9G, _pop9a Pop9W, _pop9e Event) Bool { %s }\n", effect)
	return b.String()
}
