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
)

func conformanceDriver(exports codegen.ExportTable, p conformancePlan) (string, error) {
	exported := func(name string) bool { return token.IsIdentifier(name) && token.IsExported(name) }
	fn := exports.Functions
	for _, name := range []string{"initial", "step", p.Observe, p.Allowed, p.Effects, p.Cost} {
		if name != "" && !exported(fn[name]) {
			return "", fmt.Errorf("no exported go4t function %q", name)
		}
	}
	events := exports.Variants["Event"]
	if len(events) == 0 || len(events) != len(p.Events) {
		return "", errors.New("Event mirror does not cover the conformance alphabet")
	}
	var b strings.Builder
	b.WriteString(`package main
import (
 "context"
 "encoding/json"
 "os"
 candidate "go4trun/candidate"
 c "github.com/reoring/go4t/verify/conformance"
`)
	if slices.ContainsFunc(p.fields, func(f observationField) bool { return f.labels == nil }) {
		b.WriteString(" \"strconv\"\n")
	}
	if p.Cost != "" {
		b.WriteString(" \"github.com/reoring/go4t/verify\"\n")
	}
	b.WriteString(`)
func main() {
 var req struct { Identity c.Identity; Limits c.Limits }
 if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil { panic(err) }
 ctx := context.Background()
`)
	if p.Cost != "" {
		b.WriteString(` ctx, cancel := context.WithCancel(ctx)
 defer cancel()
 invalidCost := false
`)
	}
	b.WriteString(" events := [...]candidate.Event{")
	for i, event := range events {
		if !event.Enum || event.Source != p.Events[i] || !exported(event.Name) {
			return "", fmt.Errorf("invalid Event mirror for constructor %q", p.Events[i])
		}
		fmt.Fprintf(&b, "candidate.%s,", event.Name)
	}
	fmt.Fprintf(&b, `}
 names := make([]string, len(events))
 for i, event := range events { names[i] = event.String() }
 type state = candidate.State
 m := c.Model[state]{
  Initial: candidate.%s(), Events: names,
  Step: func(s state, i int) state { return candidate.%s(s, events[i]) },
  Observe: func(s state) c.Fields {
   v := candidate.%s(s)
   return c.Fields{
`, fn["initial"], fn["step"], fn[p.Observe])
	// Keep the source spelling as the key. SPEC §8.7 uppercases only the
	// first rune for access, including on module-qualified record mirrors.
	fields := exports.Records[p.record]
	if p.record != "" && len(fields) != len(p.fields) {
		return "", fmt.Errorf("incomplete observation mirror %q", p.record)
	}
	for i, f := range p.fields {
		r, size := utf8.DecodeRuneInString(f.name)
		field := string(unicode.ToUpper(r)) + f.name[size:]
		if !exported(field) || p.record != "" && (fields[i].Name != field || !f.matchesMirror(exports, fields[i].Type)) {
			return "", fmt.Errorf("invalid observation field %q", f.name)
		}
		if f.labels == nil {
			fmt.Fprintf(&b, "    %q: strconv.FormatBool(v.%s),\n", f.name, field)
		} else {
			fmt.Fprintf(&b, "    %q: v.%s.String(),\n", f.name, field)
		}
	}
	b.WriteString("   }\n  },\n")
	if p.Allowed != "" {
		fmt.Fprintf(&b, "  Allowed: func(s state, i int) bool { return candidate.%s(s, events[i]) },\n", fn[p.Allowed])
	}
	if p.Effects != "" || p.Cost != "" {
		b.WriteString(`  Checkpoints: func(s state, i int, next state) ([]c.Mark, *uint64) {
   var marks []c.Mark
   var cost *uint64
`)
		if p.Cost != "" {
			fmt.Fprintf(&b, `   n := candidate.%s(s, events[i], next)
   if n < 0 { invalidCost = true; cancel(); return nil, nil }
   limit := uint64(n)
   cost = &limit
`, fn[p.Cost])
		}
		if p.Effects != "" {
			fmt.Fprintf(&b, `   effects := candidate.%s(s, events[i], next)
   marks = make([]c.Mark, len(effects))
   for j, effect := range effects {
    name := effect.String()
    kind := c.Effect
`, fn[p.Effects])
			if len(p.Reads) > 0 {
				b.WriteString("    switch name {\n")
				for _, label := range p.Reads {
					fmt.Fprintf(&b, "    case %q: kind = c.Read\n", label)
				}
				b.WriteString("    }\n")
			}
			b.WriteString("    marks[j] = c.Mark{Kind: kind, Name: name}\n   }\n")
		}
		b.WriteString("   return marks, cost\n  },\n")
	}
	b.WriteString(" }\n g := c.Generate(ctx, m, req.Identity, req.Limits)\n")
	if p.Cost != "" {
		b.WriteString(` if invalidCost { g = c.Generation{Verdict: verify.Unsupported, Reason: "negative model cost"} }
`)
	}
	b.WriteString(` if err := json.NewEncoder(os.Stdout).Encode(g); err != nil { panic(err) }
}
`)
	return b.String(), nil
}

func (f observationField) matchesMirror(exports codegen.ExportTable, typ string) bool {
	if f.labels == nil {
		return typ == "bool"
	}
	return slices.EqualFunc(exports.Variants[typ], f.labels, func(v codegen.ExportVariant, label string) bool {
		return v.Enum && v.Source == label
	})
}
