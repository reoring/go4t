package symbolic

import (
	"fmt"
	"go/token"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/types"
)

func replayExport(name string) bool { return token.IsIdentifier(name) && token.IsExported(name) }

// Bind source names to the actual Go mirrors, including Fn-suffixed exports.
// No discovered expression participates in initial, allowed, step or target.
func replayDriver(m *Model, x codegen.ExportTable) (string, []int64, error) {
	fn := x.Functions
	if !replayExport(fn["initial"]) || !replayExport(fn["step"]) || m.Target != "" && !replayExport(fn[m.Target]) ||
		m.Allowed != "" && !replayExport(fn[m.Allowed]) {
		return "", nil, errReplaySchema
	}
	p := m.Program
	owner := p.Modules[len(p.Modules)-1].Path
	data := make(map[string]*types.DataType)
	for id, d := range p.DataTypes {
		if p.Owners[id] == owner {
			data[p.ModuleNames[id]] = d
		}
	}
	validEnum := func(name string, labels []string) bool {
		d, variants := data[name], x.Variants[name]
		if !replayExport(name) || d == nil || len(d.TParams) != 0 || len(labels) == 0 || len(d.Ctors) != len(labels) || len(variants) != len(labels) {
			return false
		}
		for i, label := range labels {
			c, v := d.Ctors[i], variants[i]
			if len(c.Fields) != 0 || c.FieldNames != nil || p.ModuleNames[c.Name] != label ||
				!v.Enum || v.Source != label || !replayExport(v.Name) || v.Name != name+label {
				return false
			}
		}
		return true
	}
	state, fields := data["State"], x.Records["State"]
	if state == nil || len(state.TParams) != 0 || len(state.Ctors) != 1 || !validEnum("Event", m.Events) {
		return "", nil, errReplaySchema
	}
	ctor := state.Ctors[0]
	if p.ModuleNames[ctor.Name] != m.Constructor || len(fields) == 0 || len(fields) != len(ctor.FieldNames) ||
		len(fields) != len(m.Fields) || len(fields) != len(m.Initial) {
		return "", nil, errReplaySchema
	}
	var b, values strings.Builder
	b.WriteString(`package main
import (
 "bufio"
 "encoding/binary"
 "encoding/json"
 "os"
 candidate "go4trun/candidate"
)
func bit(v bool) int64 { if v { return 1 }; return 0 }
var events = [...]candidate.Event{`)
	for _, v := range x.Variants["Event"] {
		fmt.Fprintf(&b, "candidate.%s,", v.Name)
	}
	b.WriteString("}\n")
	domains := make([]int64, len(fields))
	emitted := make(map[string]bool)
	for i, f := range fields {
		// ExportField has no Source. Declaration order and first-rune
		// capitalization are part of the record ABI (SPEC §8.7).
		field := m.Fields[i]
		first, size := utf8.DecodeRuneInString(field.Name)
		if ctor.FieldNames[i] != field.Name || !replayExport(f.Name) || f.Name != string(unicode.ToUpper(first))+field.Name[size:] {
			return "", nil, errReplaySchema
		}
		switch t := types.Unalias(ctor.Fields[i]); t {
		case types.Bool:
			if field.Type != "Bool" || f.Type != "bool" {
				return "", nil, errReplaySchema
			}
			domains[i] = 2
			fmt.Fprintf(&values, "bit(s.%s),", f.Name)
		case types.Int:
			if field.Type != "Int" || f.Type != "int64" {
				return "", nil, errReplaySchema
			}
			fmt.Fprintf(&values, "s.%s,", f.Name)
		default:
			con, ok := t.(*types.TCon)
			if !ok || field.Type != f.Type || data[f.Type] == nil || con.Name != data[f.Type].Name {
				return "", nil, errReplaySchema
			}
			if !emitted[f.Type] {
				if !validEnum(f.Type, m.Enums[f.Type]) {
					return "", nil, errReplaySchema
				}
				// Map each bound constructor explicitly, not by casting Go values.
				fmt.Fprintf(&b, "func ordinal%s(v candidate.%s) int64 { switch v {\n", f.Type, f.Type)
				for n, variant := range x.Variants[f.Type] {
					fmt.Fprintf(&b, "case candidate.%s: return %d\n", variant.Name, n)
				}
				b.WriteString("}; return -1 }\n")
				emitted[f.Type] = true
			}
			domains[i] = int64(len(m.Enums[f.Type]))
			fmt.Fprintf(&values, "ordinal%s(s.%s),", f.Type, f.Name)
		}
	}
	stop := ""
	if m.Target != "" {
		stop = fmt.Sprintf("if !candidate.%s(s) { status = '!' }", fn[m.Target])
	}
	guard := ""
	if m.Allowed != "" {
		guard = fmt.Sprintf("if !candidate.%s(s, events[e]) { status = '-' }", fn[m.Allowed])
	}
	fmt.Fprintf(&b, `func main() {
 var word []int
 if json.NewDecoder(os.Stdin).Decode(&word) != nil { os.Exit(1) }
 out := bufio.NewWriter(os.Stdout)
 s := candidate.%s()
 for i := 0; ; i++ {
  e := -1
  if i < len(word) { e = word[i] }
  status := '='
  %s
  if status == '=' && e >= 0 {
   status = '+'
   %s
  }
  frame := [...]int64{int64(i),int64(e),int64(status),%s}
  if binary.Write(out, binary.LittleEndian, frame[:]) != nil { os.Exit(1) }
  if status != '+' { break }
  s = candidate.%s(s, events[e])
 }
 if out.Flush() != nil { os.Exit(1) }
}
`, fn["initial"], stop, guard, values.String(), fn["step"])
	return b.String(), domains, nil
}
