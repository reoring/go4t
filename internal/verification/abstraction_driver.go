package verification

import (
	"errors"
	"fmt"
	"go/token"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
)

func abstractionDriver(exports codegen.ExportTable, plan abstractionPlan) (string, error) {
	bindings, err := abstractionBindings(exports, plan)
	if err != nil {
		return "", err
	}
	return bindings + fmt.Sprintf(` var req a.Request
 if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil { panic(err) }
 r := a.Run(ctx, m, req)
 if invalidCost {
  r = a.Result{Verdict: %[1]q, Validation: a.Validation{Exactness: %[1]q, Reason: "negative model cost"}}
 }
 if err := json.NewEncoder(os.Stdout).Encode(r); err != nil { panic(err) }
}
`, verify.Unsupported), nil
}

func abstractionExport(name string) bool {
	return token.IsIdentifier(name) && token.IsExported(name)
}

// abstractionBindings opens a private main and binds m. The emitted-source
// comparison uses the same typed callbacks without exploring a second time.
func abstractionBindings(exports codegen.ExportTable, p abstractionPlan) (string, error) {
	pr, cf := p.progress, p.conformance
	fn := exports.Functions
	for _, group := range [][]string{
		{"initial", "step", pr.Allowed, pr.Trigger, pr.Goal, pr.Enabled, pr.Taken, cf.Observe, cf.Effects, cf.Cost},
		p.Invariants, p.Predicates,
	} {
		for _, name := range group {
			if name != "" && !abstractionExport(fn[name]) {
				return "", fmt.Errorf("no exported go4t function %q", name)
			}
		}
	}
	events := exports.Variants["Event"]
	if len(events) == 0 || len(events) != len(p.Events) {
		return "", errors.New("Event mirror does not cover the abstraction alphabet")
	}
	observations, err := abstractionObservations(exports, cf)
	if err != nil {
		return "", err
	}
	facts, err := abstractionFacts(exports, p.facts)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(`package main
import (
 "context"
 "encoding/json"
 "os"
 candidate "go4trun/candidate"
 a "github.com/reoring/go4t/verify/abstraction"
`)
	if cf.Observe != "" || p.facts != nil {
		b.WriteString(" c \"github.com/reoring/go4t/verify/conformance\"\n")
	}
	boolean := func(f abstractionColumn) bool { return f.boolean }
	if slices.ContainsFunc(observations, boolean) || slices.ContainsFunc(facts, boolean) {
		b.WriteString(" \"strconv\"\n")
	}
	b.WriteString(`)
func main() {
 ctx, cancel := context.WithCancel(context.Background())
 defer cancel()
 invalidCost := false
 events := [...]candidate.Event{`)
	for i, event := range events {
		if !event.Enum || event.Source != p.Events[i] || !abstractionExport(event.Name) {
			return "", fmt.Errorf("invalid Event mirror for constructor %q", p.Events[i])
		}
		fmt.Fprintf(&b, "candidate.%s,", event.Name)
	}
	fmt.Fprintf(&b, `}
 type state = candidate.State
 m := a.Model[state]{
  Initial: candidate.%s(), Events: %#v,
  Step: func(s state, i int) state { return candidate.%s(s, events[i]) },
`, fn["initial"], p.Events, fn["step"])
	if pr.Allowed != "" {
		fmt.Fprintf(&b, "  Allowed: func(s state, i int) bool { return candidate.%s(s, events[i]) },\n", fn[pr.Allowed])
	}
	b.WriteString("  Label: func(s state) a.StateLabel {\n   var l a.StateLabel\n")
	if len(p.Invariants) != 0 {
		b.WriteString("   l.Safety = []bool{")
		for _, name := range p.Invariants {
			fmt.Fprintf(&b, "candidate.%s(s),", fn[name])
		}
		b.WriteString("}\n")
	}
	if cf.Observe != "" {
		fmt.Fprintf(&b, "   v := candidate.%s(s)\n   l.Observation = ", fn[cf.Observe])
		writeAbstractionColumns(&b, observations)
	}
	if p.Progress != "" {
		fmt.Fprintf(&b, "   l.Trigger, l.Goal = candidate.%s(s), candidate.%s(s)\n", fn[pr.Trigger], fn[pr.Goal])
		if pr.Enabled != "" {
			fmt.Fprintf(&b, `   l.Enabled = make([]bool, len(events))
   for i, event := range events { l.Enabled[i] = candidate.%s(s, event) }
`, fn[pr.Enabled])
		}
	}
	b.WriteString("   return l\n  },\n")
	if p.Progress != "" || cf.Cost != "" || cf.Effects != "" {
		b.WriteString("  Output: func(s state, i int, next state) a.TransitionOutput {\n   var out a.TransitionOutput\n")
		if pr.Taken != "" {
			fmt.Fprintf(&b, "   out.Taken = candidate.%s(s, events[i], next)\n", fn[pr.Taken])
		} else if p.Progress != "" {
			b.WriteString("   out.Taken = true\n")
		}
		if cf.Cost != "" {
			fmt.Fprintf(&b, `   n := candidate.%s(s, events[i], next)
   if n < 0 { invalidCost = true; cancel(); return a.TransitionOutput{} }
   limit := uint64(n)
   out.Cost = &limit
`, fn[cf.Cost])
		}
		if cf.Effects != "" {
			fmt.Fprintf(&b, `   effects := candidate.%s(s, events[i], next)
   if len(effects) != 0 { out.Marks = make([]c.Mark, len(effects)) }
   for j, effect := range effects {
    name := effect.String()
    kind := c.Effect
`, fn[cf.Effects])
			if len(p.Reads) != 0 {
				b.WriteString("    switch name {\n")
				for _, label := range p.Reads {
					fmt.Fprintf(&b, "    case %q: kind = c.Read\n", label)
				}
				b.WriteString("    }\n")
			}
			b.WriteString("    out.Marks[j] = c.Mark{Kind: kind, Name: name}\n   }\n")
		}
		b.WriteString("   return out\n  },\n")
	}
	if p.facts != nil {
		b.WriteString("  Facts: func(s state) c.Fields { return ")
		writeAbstractionColumns(&b, facts)
		b.WriteString("  },\n")
	}
	if len(p.Predicates) != 0 {
		b.WriteString("  Predicate: func(s state, name string) bool {\n   switch name {\n")
		for _, name := range p.Predicates {
			fmt.Fprintf(&b, "   case %q: return candidate.%s(s)\n", name, fn[name])
		}
		b.WriteString("   }\n   panic(\"unknown abstraction predicate\")\n  },\n")
	}
	b.WriteString(" }\n")
	return b.String(), nil
}

// Keys are source spellings, not the exported selectors used to access the
// typed values. Only checked mirror identifiers may become Go expressions.
type abstractionColumn struct {
	key, access string
	boolean     bool
}

func writeAbstractionColumns(b *strings.Builder, columns []abstractionColumn) {
	b.WriteString("c.Fields{\n")
	for _, f := range columns {
		if f.boolean {
			fmt.Fprintf(b, "    %q: strconv.FormatBool(%s),\n", f.key, f.access)
		} else {
			fmt.Fprintf(b, "    %q: %s.String(),\n", f.key, f.access)
		}
	}
	b.WriteString("   }\n")
}

func abstractionFieldName(name string) string {
	r, size := utf8.DecodeRuneInString(name)
	return string(unicode.ToUpper(r)) + name[size:]
}

func abstractionObservations(exports codegen.ExportTable, cf conformancePlan) ([]abstractionColumn, error) {
	fields := exports.Records[cf.record]
	if cf.record != "" && len(fields) != len(cf.fields) {
		return nil, fmt.Errorf("incomplete observation mirror %q", cf.record)
	}
	var columns []abstractionColumn
	for i, f := range cf.fields {
		field := abstractionFieldName(f.name)
		if !abstractionExport(field) || cf.record != "" && (fields[i].Name != field || !f.matchesMirror(exports, fields[i].Type)) {
			return nil, fmt.Errorf("invalid observation field %q", f.name)
		}
		columns = append(columns, abstractionColumn{f.name, "v." + field, f.labels == nil})
	}
	return columns, nil
}

func abstractionFacts(exports codegen.ExportTable, prog *types.Program) ([]abstractionColumn, error) {
	if prog == nil {
		return nil, nil
	}
	var columns []abstractionColumn
	var visit func(*types.DataType, string, string, string) error
	visit = func(data *types.DataType, mirror, path, access string) error {
		ctor := data.Ctors[0]
		if ctor.FieldNames == nil {
			if !slices.EqualFunc(exports.Variants[mirror], data.Ctors, func(v codegen.ExportVariant, c *types.Ctor) bool {
				return v.Enum && v.Source == prog.ModuleNames[c.Name]
			}) {
				return fmt.Errorf("invalid enum mirror for %q", mirror)
			}
			if path == "" {
				path = "state"
			}
			columns = append(columns, abstractionColumn{path, access, false})
			return nil
		}
		fields := exports.Records[mirror]
		if len(fields) != len(ctor.Fields) {
			return fmt.Errorf("incomplete state mirror %q", mirror)
		}
		if path != "" {
			path += "."
		}
		for i, field := range fields {
			name := ctor.FieldNames[i]
			if !abstractionExport(field.Name) || field.Name != abstractionFieldName(name) {
				return fmt.Errorf("invalid state field %q", path+name)
			}
			expr := access + "." + field.Name
			t := types.Unalias(ctor.Fields[i])
			if t == types.Bool {
				if field.Type != "bool" {
					return fmt.Errorf("invalid Bool mirror for %q", path+name)
				}
				columns = append(columns, abstractionColumn{path + name, expr, true})
			} else if err := visit(conformanceData(prog, t), field.Type, path+name, expr); err != nil {
				return err
			}
		}
		return nil
	}
	owner := prog.Modules[len(prog.Modules)-1].Path
	for id, data := range prog.DataTypes {
		if prog.Owners[id] == owner && prog.ModuleNames[id] == "State" {
			if err := visit(data, "State", "", "s"); err != nil {
				return nil, err
			}
			return columns, nil
		}
	}
	return nil, errors.New("missing State declaration")
}
