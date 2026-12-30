package lab

import (
	"fmt"
	"math/bits"
	"reflect"
	"slices"
	"strings"
	"testing"

	m "go4trun/refinement"
)

func guardFields(t *testing.T, states []m.Detail) []predicateFormula {
	var fields []predicateFormula
	for j, field := range reflect.VisibleFields(reflect.TypeOf(m.Detail{})) {
		if field.Type.Kind() != reflect.Bool {
			continue
		}
		f := predicateFormula{text: strings.ToLower(field.Name[:1]) + field.Name[1:]}
		for i, d := range states {
			if reflect.ValueOf(d).Field(j).Bool() {
				f.yes |= 1 << i
			}
		}
		fields = append(fields, f)
	}
	slices.SortFunc(fields, func(a, b predicateFormula) int { return strings.Compare(a.text, b.text) })

	// B deduplicates truth tables. Keep alternatives that agree only on
	// reachable states by reserving high bits for all-zero, all-one and
	// each single flip of both. These distinguish functions of <=2 fields
	// (each essential field changes at least one probe). Never fit on them.
	n := len(fields)
	if len(states)+2*(n+1) > 64 {
		t.Fatal("Release rows and vocabulary probes exceed 64 bits")
	}
	for i := range fields {
		one := uint64(1) << i
		fields[i].yes |= (one | ^one<<(n+1)) << len(states)
	}
	return fields
}

// B tries signed literals before binary forms, in sorted field order.
// Count minima by literal count; do not conflate ties on the fitting domain
// with agreement on all reachable rows.
func guardFit(t *testing.T, kind string, fields, forms []predicateFormula, all, domain, target uint64) predicateFormula {
	best, ok := predicateFit(forms, domain, target)
	if !ok {
		t.Fatalf("no %s for %b on %b", kind, target, domain)
	}
	first, _, binary := strings.Cut(best.text, " ")
	var minima, equivalent, local int
	var example string
	for _, f := range forms {
		if f.yes&domain != target {
			continue
		}
		if strings.Contains(f.text, " ") == binary {
			minima++
		}
		if f == best {
			continue
		}
		if (f.yes^best.yes)&all == 0 {
			equivalent++
		} else {
			local++
		}
		if example == "" {
			example = f.text
		}
	}

	// Remove one discovered input, not a predetermined comparison or guard.
	missing := strings.TrimPrefix(first, "!")
	limited := slices.DeleteFunc(slices.Clone(fields), func(f predicateFormula) bool { return f.text == missing })
	restricted := predicateVocabulary(domain, limited...)
	if alt, ok := predicateFit(restricted, domain, target); ok {
		t.Fatalf("%s still expressible without %s: %s", kind, missing, alt.text)
	}
	t.Logf("I %s=%s minima=%d alternatives: reachable-equivalent=%d domain-only=%d example=%q; without %s no fit among %d tables", kind, best.text, minima, equivalent, local, example, missing, len(restricted))
	return best
}

// Check the selected spelling on raw values, independently of row numbers
// and the bit arithmetic used to enumerate candidates.
func guardValue(d m.Detail, expr string) bool {
	literal := func(token string) bool {
		name, negated := strings.CutPrefix(token, "!")
		return reflect.ValueOf(d).FieldByName(strings.ToUpper(name[:1])+name[1:]).Bool() != negated
	}
	parts := strings.Fields(expr)
	x := literal(parts[0])
	if len(parts) == 1 {
		return x
	}
	y := literal(parts[2])
	switch parts[1] {
	case "&&":
		return x && y
	case "||":
		return x || y
	case "==":
		return x == y
	}
	panic("unknown predicate operator: " + parts[1])
}

func TestGuardSynthesis(t *testing.T) {
	for repairs := range 3 {
		s, states := release(repairs)
		fields := guardFields(t, states)
		forms := predicateVocabulary(^uint64(0), fields...)
		all := (uint64(1) << len(states)) - 1
		patch := m.CommandPatch.String()
		words := 0
		for e, name := range s.Events {
			if name != patch && name != "RefreshUID" && name != "RefreshVersion" {
				continue
			}
			word := patch
			if name != patch {
				word = name + "->" + patch
			}
			words++
			t.Run(fmt.Sprintf("repairs=%d/%s", repairs, word), func(t *testing.T) {
				replay := func(i int) []m.Mark {
					if name != patch {
						i = s.Step(i, e).To
					}
					return m.DetailStep(states[i], m.CommandPatch, m.FaultCorrect).F1.Marks
				}
				var attempted, rejected uint64
				for i := range states {
					trace := replay(i)
					if slices.Contains(trace, m.MarkTryPatch) {
						attempted |= 1 << i
					}
					if slices.Contains(trace, m.MarkRejectPatch) {
						rejected |= 1 << i
					}
				}
				g := guardFit(t, "guard", fields, forms, all, all, attempted)
				c := guardFit(t, "condition", fields, forms, all, attempted, rejected)
				unguarded := 0
				for i, d := range states {
					trace := replay(i)
					try, reject := slices.Contains(trace, m.MarkTryPatch), slices.Contains(trace, m.MarkRejectPatch)
					active, stale := guardValue(d, g.text), guardValue(d, c.text)
					if active != try || (active && stale) != reject {
						t.Fatalf("%s && (%s) disagrees with replay from %+v: %v", g.text, c.text, d, trace)
					}
					if stale != reject {
						unguarded++
					}
				}

				// Even keeping the condition fixed, rejection alone permits
				// guards that predict different attempts (not just swapped terms).
				ambiguous := map[uint64]bool{}
				var witness predicateFormula
				for _, alt := range forms {
					if mask := alt.yes & all; mask != attempted && mask&c.yes == rejected {
						if len(ambiguous) == 0 {
							witness = alt
						}
						ambiguous[mask] = true
					}
				}
				t.Logf("I %s fields=%d candidates=%d checked=%d TryPatch=%d RejectPatch=%d unguarded errors=%d; rejection-only alternative guard tables=%d e.g. %s && (%s) attempt errors=%d", word, len(fields), len(forms), len(states), bits.OnesCount64(attempted), bits.OnesCount64(rejected), unguarded, len(ambiguous), witness.text, c.text, bits.OnesCount64((witness.yes^attempted)&all))
				if g.text != "armed" || rejected == 0 || rejected == attempted || len(ambiguous) == 0 || unguarded == 0 || name == patch && unguarded != 3 {
					t.Fatal("missing attempt guard, Patch decision or negative control")
				}
			})
		}
		if words != repairs+1 {
			t.Fatalf("repairs=%d checked %d Patch words", repairs, words)
		}
	}
}
