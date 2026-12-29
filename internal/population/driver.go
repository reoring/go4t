package population

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
	engine "github.com/reoring/go4t/verify/population"
)

// execute builds once per diagnostic. Only the run, including initialization
// and all calls to the model, is charged to the execution timeout.
func execute(ctx context.Context, s *System, op Operation, timeout time.Duration) (Diagnostic, error) {
	if err := ctx.Err(); err != nil {
		return Diagnostic{}, err
	}
	if op.Search != nil {
		if op.Pool != nil || op.Pairs != 0 {
			return Diagnostic{}, errors.New("expected one population operation")
		}
		// A nil slice behind a non-nil pointer still denotes an empty replay.
		// JSON null would instead request a graph search.
		if op.Search.Replay != nil && *op.Search.Replay == nil {
			q := *op.Search
			q.Replay = &[]engine.Action{}
			op.Search = &q
		}
	} else if err := checkDriverPool(s.Extra, op.Pool); err != nil {
		return Diagnostic{}, err
	}
	input, err := json.Marshal(op)
	if err != nil {
		return Diagnostic{}, err
	}
	module, err := driver.New()
	if err != nil {
		return Diagnostic{}, err
	}
	defer module.Close()
	if err := module.CheckForeign(s.Program); err != nil {
		return Diagnostic{}, err
	}
	pkg, err := codegen.GeneratePackage(s.Program, "candidate", module.Dir, codegen.Options{})
	if err != nil {
		return Diagnostic{}, err
	}
	source, err := populationDriver(s, pkg.Exports)
	if err != nil {
		return Diagnostic{}, fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	if err := module.WritePackage("candidate", pkg.Sources); err != nil {
		return Diagnostic{}, err
	}
	if err := module.Build(ctx, source); err != nil {
		return Diagnostic{}, err
	}
	var d Diagnostic
	if err := module.RunJSON(ctx, timeout, input, &d); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return Diagnostic{}, fmt.Errorf("%w: diagnostic execution timeout", ErrBound)
		}
		return Diagnostic{}, err
	}
	if err := validateDiagnostic(s, op, d); err != nil {
		return Diagnostic{}, err
	}
	return d, nil
}

// Named candidates occupy the same prefix in the pool and Model.Extra.
// No name from the operation is ever treated as an executable identifier.
func checkDriverPool(extra []Predicate, pool []engine.Helper) error {
	if len(pool) < len(extra) {
		return errors.New("incomplete population candidate pool")
	}
	for i, h := range pool {
		if i < len(extra) {
			if h.Function != extra[i].Name || h.Arity != extra[i].Arity {
				return fmt.Errorf("population candidate %d does not match %q", i, extra[i].Name)
			}
		} else if h.Function != "" {
			return fmt.Errorf("unexpected population candidate function %q", h.Function)
		}
	}
	return nil
}

func mirrorIdentifier(name string) bool { return token.IsIdentifier(name) && token.IsExported(name) }

// Emit conversions in both directions, except for the input-only alphabet.
// Initial values and both components of every transition use the same packers.
func writeOrdinal(b *strings.Builder, p *types.Program, exports codegen.ExportTable, tag string, d Domain) error {
	if d.Kind == "bool" && d.Name == "Bool" && d.Constructor == "" && len(d.Fields) == 0 && len(d.Variants) == 0 {
		fmt.Fprintf(b, "func from%s(n int) bool { return n != 0 }\nfunc to%s(v bool) int { if v { return 1 }; return 0 }\n", tag, tag)
		return nil
	}
	// A prelude collision qualifies the checked type, not its Go mirror.
	owner := p.Modules[len(p.Modules)-1].Path
	data := p.DataTypes[d.Name]
	if data == nil || p.Owners[d.Name] != owner {
		data = nil
		for id, t := range p.DataTypes {
			if p.Owners[id] == owner && p.ModuleNames[id] == d.Name {
				data = t
				break
			}
		}
	}
	if !mirrorIdentifier(d.Name) || data == nil || len(data.TParams) != 0 || d.Count() <= 0 {
		return fmt.Errorf("invalid population domain %q", d.Name)
	}
	switch d.Kind {
	case "enum":
		variants := exports.Variants[d.Name]
		if d.Constructor != "" || len(d.Fields) != 0 || len(data.Ctors) != len(d.Variants) || len(variants) != len(d.Variants) {
			return fmt.Errorf("%s mirror does not cover the checked enum", d.Name)
		}
		fmt.Fprintf(b, "var values%s = [...]candidate.%s{", tag, d.Name)
		for i, v := range variants {
			c := data.Ctors[i]
			if len(c.Fields) != 0 || c.FieldNames != nil || p.ModuleNames[c.Name] != d.Variants[i] ||
				!v.Enum || v.Source != d.Variants[i] || !mirrorIdentifier(v.Name) || v.Name != d.Name+v.Source {
				return fmt.Errorf("invalid %s mirror for constructor %q", d.Name, d.Variants[i])
			}
			fmt.Fprintf(b, "candidate.%s,", v.Name)
		}
		fmt.Fprintf(b, "}\nfunc from%s(n int) candidate.%s { return values%s[n] }\n", tag, d.Name, tag)
		if tag != "E" {
			fmt.Fprintf(b, "func to%s(v candidate.%s) int { switch v {\n", tag, d.Name)
			for i, v := range variants {
				fmt.Fprintf(b, "case candidate.%s: return %d\n", v.Name, i)
			}
			b.WriteString("}; panic(\"invalid population enum value\") }\n")
		}
	case "record":
		fields, ok := exports.Records[d.Name]
		if !ok || len(data.Ctors) != 1 || len(d.Variants) != 0 || len(fields) != len(d.Fields) {
			return fmt.Errorf("%s mirror does not cover the checked record", d.Name)
		}
		c := data.Ctors[0]
		if c.FieldNames == nil || p.ModuleNames[c.Name] != d.Constructor || !slices.Equal(c.FieldNames, d.Fields) {
			return fmt.Errorf("%s mirror does not match the checked record", d.Name)
		}
		fmt.Fprintf(b, "func from%s(n int) candidate.%s { return candidate.%s{", tag, d.Name, d.Name)
		for i, f := range fields {
			// ExportField has no source spelling. The mirror uppercases the
			// first rune and preserves the declaration order (SPEC §8.7).
			first, size := utf8.DecodeRuneInString(d.Fields[i])
			if types.Unalias(c.Fields[i]) != types.Bool || f.Type != "bool" ||
				!mirrorIdentifier(f.Name) || f.Name != string(unicode.ToUpper(first))+d.Fields[i][size:] {
				return fmt.Errorf("invalid Bool mirror for %s.%s", d.Name, d.Fields[i])
			}
			fmt.Fprintf(b, "%s: n & (1 << %d) != 0,", f.Name, i)
		}
		fmt.Fprintf(b, "} }\nfunc to%s(v candidate.%s) int { n := 0\n", tag, d.Name)
		for i, f := range fields {
			fmt.Fprintf(b, "if v.%s { n |= 1 << %d }\n", f.Name, i)
		}
		b.WriteString("return n }\n")
	default:
		return fmt.Errorf("invalid population domain kind %q", d.Kind)
	}
	return nil
}

func populationDriver(s *System, exports codegen.ExportTable) (string, error) {
	var b strings.Builder
	b.WriteString(`package main
import (
 "encoding/json"
 "os"
 candidate "go4trun/candidate"
 engine "github.com/reoring/go4t/verify/population"
)
`)
	for _, input := range []struct {
		tag string
		d   Domain
	}{{"G", s.Shared}, {"W", s.Worker}, {"E", Domain{Name: "Event", Kind: "enum", Variants: s.Events}}} {
		if err := writeOrdinal(&b, s.Program, exports, input.tag, input.d); err != nil {
			return "", err
		}
	}
	// Use only exact source keys, including when a collision gave a Go
	// wrapper an Fn suffix. ExportTable.Function also accepts Go spellings.
	fn := exports.Functions
	for _, name := range []string{"initialShared", "initialWorker", s.Step} {
		if !mirrorIdentifier(fn[name]) {
			return "", fmt.Errorf("no exported go4t function %q", name)
		}
	}
	fmt.Fprintf(&b, `func main() {
 var op struct { Search *engine.Search; Pool []engine.Helper; Pairs uint64 }
 if err := json.NewDecoder(os.Stdin).Decode(&op); err != nil { panic(err) }
 m := engine.Model{
 SharedCount: %d, WorkerCount: %d, Events: %#v,
 InitialShared: toG(candidate.%s()), InitialWorker: toW(candidate.%s()),
 Step: func(g,a,e int) (int,int) {
  next := candidate.%s(fromG(g),fromW(a),fromE(e))
  return toG(next.F0), toW(next.F1)
 },
`, s.Shared.Count(), s.Worker.Count(), s.Events, fn["initialShared"], fn["initialWorker"], fn[s.Step])
	args := [...]string{"fromG(g)", "fromG(g),fromW(a)", "fromG(g),fromW(a),fromW(b)"}
	for _, pred := range []struct{ key, name, params, args string }{
		{"Global", s.Global, "g", args[0]},
		{"Local", s.Local, "g,a", args[1]},
		{"Pair", s.Pair, "g,a,b", args[2]},
		{"Effect", s.Effect, "g,a,e", "fromG(g),fromW(a),fromE(e)"},
	} {
		if pred.key == "Pair" && pred.name == "" {
			continue // Select distinguishes absence from a binary obligation.
		}
		body := "true"
		if pred.name != "" {
			if !mirrorIdentifier(fn[pred.name]) {
				return "", fmt.Errorf("no exported go4t function %q", pred.name)
			}
			body = "candidate." + fn[pred.name] + "(" + pred.args + ")"
		}
		fmt.Fprintf(&b, " %s: func(%s int) bool { return %s },\n", pred.key, pred.params, body)
	}
	b.WriteString(" Extra: []func(g,a,b int) bool{\n")
	for _, pred := range s.Extra {
		if pred.Arity < 0 || pred.Arity >= len(args) || !mirrorIdentifier(fn[pred.Name]) {
			return "", fmt.Errorf("invalid population candidate function %q", pred.Name)
		}
		fmt.Fprintf(&b, " func(g,a,b int) bool { return candidate.%s(%s) },\n", fn[pred.Name], args[pred.Arity])
	}
	b.WriteString(` },
 }
 var d struct {
  Search *engine.Result "json:\"search,omitempty\""
  Selection *engine.Selection "json:\"selection,omitempty\""
 }
 if op.Search != nil {
  r := engine.Explore(m, *op.Search)
  d.Search = &r
 } else {
  r := engine.Select(m, op.Pool, op.Pairs)
  d.Selection = &r
 }
 if err := json.NewEncoder(os.Stdout).Encode(d); err != nil { panic(err) }
}
`)
	return b.String(), nil
}

// A partial report must not masquerade as a fixed point or a completed BFS.
func validateDiagnostic(s *System, op Operation, d Diagnostic) error {
	q := op.Search
	if q == nil {
		r := d.Selection
		if r == nil || d.Search != nil {
			return errors.New("missing or ambiguous population selection")
		}
		if r.Pairs > min(op.Pairs, engine.MaxPairs) || r.Rounds < 0 || r.Rounds > len(op.Pool)+1 {
			return errors.New("invalid population selection work")
		}
		if r.Bound != "" || r.Problem != "" {
			if r.Bound != "" && r.Problem != "" || len(r.Kept) != 0 {
				return errors.New("inconsistent failed population selection")
			}
			return nil
		}
		// Every completed round charges at least all actor/event valuations,
		// including excluded predecessors. Divide to avoid product overflow.
		if r.Rounds == 0 || r.Pairs/uint64(s.Shared.Count())/uint64(s.Worker.Count())/uint64(len(s.Events)) < uint64(r.Rounds) {
			return errors.New("incomplete population selection rounds")
		}
		last := -1
		for _, i := range r.Kept {
			if i <= last || i >= len(op.Pool) {
				return errors.New("invalid retained population schema")
			}
			last = i
		}
		return nil
	}
	r := d.Search
	if r == nil || d.Selection != nil {
		return errors.New("missing or ambiguous population search result")
	}
	if r.Verdict != verify.Counterexample && (r.Trace != nil || r.Failed != "") {
		return errors.New("population trace without a counterexample")
	}
	switch r.Verdict {
	case verify.Exhaustive, verify.Tested:
		if (q.Replay != nil) != (r.Verdict == verify.Tested) {
			return errors.New("population search scope mismatch")
		}
	case verify.Counterexample:
		if r.Trace == nil {
			return errors.New("missing population counterexample trace")
		}
		trace := *r.Trace
		if !(r.Failed == "global" && s.Global != "" || r.Failed == "local" && s.Local != "" ||
			r.Failed == "pair" && s.Pair != "" && q.Size >= 2 || r.Failed == "effect" && s.Effect != "" && len(trace) != 0) {
			return errors.New("invalid population counterexample predicate")
		}
		if q.Replay == nil && q.Depth >= 0 && len(trace) > q.Depth ||
			q.Replay != nil && (len(trace) > len(*q.Replay) || !slices.Equal(trace, (*q.Replay)[:len(trace)])) {
			return errors.New("invalid population counterexample prefix")
		}
		for _, a := range trace {
			if a.Actor < 0 || a.Actor >= q.Size || !slices.Contains(s.Events, a.Event) {
				return errors.New("invalid population counterexample action")
			}
		}
	case verify.Bounded, verify.Unknown, verify.Unsupported:
		if r.Reason == "" {
			return errors.New("missing population search diagnostic")
		}
		if r.Verdict != verify.Bounded {
			return nil
		}
	default:
		return errors.New("invalid finite population verdict")
	}
	if r.Checked == 0 || q.Replay == nil && q.States > 0 && r.Checked > uint64(q.States) ||
		q.Replay != nil && r.Checked > uint64(len(*q.Replay))+1 {
		return errors.New("invalid population search work")
	}
	return nil
}
