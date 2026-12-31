package verification

import (
	"errors"
	"fmt"
	"strings"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify/reach"
)

// bindFiniteModel has already checked initial() State. Derive the axes from
// its declared result, not from calls to initial, step or any selector.
func reachDomain(prog *types.Program, owner string) ([]observationField, int, error) {
	for id, fn := range prog.Funcs {
		if prog.Owners[id] != owner || prog.ModuleNames[id] != "initial" {
			continue
		}
		t := fn.Scheme.Type.Ret
		if labels := conformanceEnum(prog, t); labels != nil {
			return []observationField{{labels: labels}}, len(labels), nil
		}
		var record conformancePlan
		if err := record.bindObservation(prog, t); err != nil {
			return nil, 0, fmt.Errorf("vacuity requires an enum State or flat Bool/enum record: %w", err)
		}
		size := 1
		for _, field := range record.fields {
			n := len(field.labels)
			if field.labels == nil {
				n = 2
			}
			if size > reach.DomainLimit/n {
				// Only the fact of overflow is needed. Never materialize a
				// prefix and pass it off as the domain.
				return nil, reach.DomainLimit + 1, nil
			}
			size *= n
		}
		return record.fields, size, nil
	}
	return nil, 0, errors.New("missing initial State declaration")
}

// An ordinal is decoded in mixed radix. Emit each enum's actual exported
// constants once, even if several fields have the same type.
func writeVacuity(b *strings.Builder, exports codegen.ExportTable, plan reachPlan) error {
	fn := exports.Functions[plan.invariant]
	if !abstractionExport(fn) {
		return fmt.Errorf("no exported go4t function %q", plan.invariant)
	}
	fmt.Fprintf(b, " domain := reach.Domain[state]{Size:%d}\n", plan.size)
	if plan.size <= reach.DomainLimit {
		fields := exports.Records["State"]
		if plan.axes[0].name != "" && len(fields) != len(plan.axes) {
			return errors.New("incomplete vacuity State mirror")
		}
		choices := make(map[string]int)
		var body strings.Builder
		for i, axis := range plan.axes {
			typ, dst := "State", "s"
			if axis.name != "" {
				field := fields[i]
				if !abstractionExport(field.Name) || field.Name != abstractionFieldName(axis.name) {
					return fmt.Errorf("invalid State field mirror %q", axis.name)
				}
				typ, dst = field.Type, "s."+field.Name
			}
			if !axis.matchesMirror(exports, typ) {
				return fmt.Errorf("invalid vacuity domain mirror %q", typ)
			}
			if axis.labels == nil {
				fmt.Fprintf(&body, "  %s = n%%2 != 0; n /= 2\n", dst)
				continue
			}
			if !abstractionExport(typ) {
				return fmt.Errorf("invalid State enum mirror %q", typ)
			}
			if _, ok := choices[typ]; !ok {
				choices[typ] = i
				fmt.Fprintf(b, " axis%d := [...]candidate.%s{", i, typ)
				for _, v := range exports.Variants[typ] {
					if !abstractionExport(v.Name) {
						return fmt.Errorf("invalid State enum constant %q", v.Name)
					}
					fmt.Fprintf(b, "candidate.%s,", v.Name)
				}
				b.WriteString("}\n")
			}
			fmt.Fprintf(&body, "  %s = axis%d[n%%%d]; n /= %d\n", dst, choices[typ], len(axis.labels), len(axis.labels))
		}
		b.WriteString(" domain.At = func(n int) state {\n  var s state\n")
		b.WriteString(body.String())
		b.WriteString("  return s\n }\n")
	}
	fmt.Fprintf(b, " result := reach.AnalyzeVacuity(context.Background(), p, m, domain, candidate.%s, req.Limits, req.Sensitivity)\n", fn)
	return nil
}
