package freshness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/verify"
)

// A single private binary runs the original policy, never the attempted
// proofs. Each search or replay gets its own process and execution budget.
type witnesses struct {
	policy    *Policy
	module    *driver.Module
	buildErr  error
	functions map[string]string
	fields    map[string]string
}

func (w *witnesses) close() {
	if w.module != nil {
		w.module.Close()
	}
}

func (w *witnesses) build(ctx context.Context) error {
	module, err := driver.New()
	if err != nil {
		return err
	}
	w.module = module
	if err := module.CheckForeign(w.policy.program); err != nil {
		return err
	}
	pkg, err := codegen.GeneratePackage(w.policy.program, "candidate", module.Dir, codegen.Options{})
	if err != nil {
		return err
	}
	world := pkg.Exports.Records["World"]
	if len(world) == 0 {
		return errors.New("expected an exported World record")
	}
	w.fields = make(map[string]string, len(world))
	for _, field := range world {
		switch field.Type {
		case "int64", "string", "bool":
			w.fields[field.Name] = field.Type
		default:
			return errors.New("World replay requires Int, Bool or String fields")
		}
	}
	w.functions = pkg.Exports.Functions
	if err := module.WritePackage("candidate", pkg.Sources); err != nil {
		return err
	}
	return module.Build(ctx, witnessDriver(w.policy.sigs, w.functions))
}

func (w *witnesses) run(ctx context.Context, o Obligation, replay []json.RawMessage, timeout time.Duration) (verify.Report, error) {
	var report verify.Report
	if w.policy == nil || timeout <= 0 {
		return report, errors.New("expected a freshness policy and a positive timeout")
	}
	if replay != nil && len(replay) != 2 {
		return report, errors.New("expected exactly two World inputs for replay")
	}
	for _, name := range [...]string{o.Fact.Name, o.Under} {
		if _, ok := w.policy.sigs[name]; !ok {
			return report, fmt.Errorf("unknown stability function %q", name)
		}
	}
	if err := w.policy.sigs.obligation(o); err != nil {
		return report, err
	}
	if w.module == nil && w.buildErr == nil {
		w.buildErr = w.build(ctx)
	}
	if w.buildErr != nil {
		return report, w.buildErr
	}
	if w.functions[o.Fact.Name] == "" || w.functions[o.Under] == "" {
		return report, fmt.Errorf("expected exported predicate %q and relation %q", o.Fact.Name, o.Under)
	}
	for i, raw := range replay {
		if err := validateWorld(w.fields, raw); err != nil {
			return report, fmt.Errorf("replay input %d: %w", i, err)
		}
	}
	// nil encodes as null (search); a pair is decoded into typed Worlds in
	// the driver. No replay data becomes Go source or passes through float64.
	input, err := json.Marshal(replay)
	if err != nil {
		return report, err
	}
	report, err = w.module.Run(ctx, timeout, input, o.Fact.Name, o.Under, strconv.FormatBool(o.Fact.Negated))
	if replay == nil && report.Verdict == verify.Exhaustive {
		report.Verdict = verify.Unknown
		report.Reason = "no counterexample in the finite World domain"
	}
	return report, err
}

// Only the resolved Go export names enter the driver as identifiers. A
// source function colliding with a type may have a different Go spelling.
func witnessDriver(sigs signatures, functions map[string]string) string {
	names := make([]string, 0, len(sigs))
	for name, arity := range sigs {
		if (arity == 1 || arity == 2) && functions[name] != "" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	var b strings.Builder
	b.WriteString(driver.Head)
	b.WriteString(`import "github.com/reoring/go4t/verify/finite"
var predicates = map[string]func(candidate.World) bool{
`)
	for _, name := range names {
		if sigs[name] == 1 {
			fmt.Fprintf(&b, "%q: candidate.%s,\n", name, functions[name])
		}
	}
	b.WriteString(`}
var relations = map[string]func(candidate.World, candidate.World) bool{
`)
	for _, name := range names {
		if sigs[name] == 2 {
			fmt.Fprintf(&b, "%q: candidate.%s,\n", name, functions[name])
		}
	}
	b.WriteString(`}
func main() {
 var pair *[2]candidate.World
 if err := json.NewDecoder(os.Stdin).Decode(&pair); err != nil { panic(err) }
 predicate, relation := predicates[os.Args[1]], relations[os.Args[2]]
 negated := os.Args[3] == "true"
 fact := func(w candidate.World) bool { return predicate(w) != negated }
 stable := func(old, next candidate.World) bool {
  return !fact(old) || !relation(old, next) || fact(next)
 }
 var result verify.Report
 if pair == nil {
  domain := verify.Domain{Ints: []int64{0, 1, -1}, Strings: []string{"", "a", "b"}, Limit: 100000}
  result = finite.Compare(func(candidate.World, candidate.World) bool { return true }, stable, domain)
 } else {
  // finite.Replay accepts scalar arguments only. Close over the typed
  // pair to reuse its one-shot comparison and panic handling.
  result = finite.Replay(func() bool { return true }, func() bool { return stable(pair[0], pair[1]) }, nil)
  if result.Verdict == verify.Counterexample { result.Inputs = []any{pair[0], pair[1]} }
 }
 if err := json.NewEncoder(os.Stdout).Encode(result); err != nil { panic(err) }
}
`)
	return b.String()
}

// Decoding directly into a struct silently accepts missing, duplicate,
// case-folded and null fields. Check a complete, exact object first.
func validateWorld(fields map[string]string, raw json.RawMessage) error {
	if !validWorldJSON(raw) {
		return errors.New("invalid World JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if open, _ := dec.Token(); open != json.Delim('{') {
		return errors.New("expected a World object")
	}
	seen := make(map[string]bool, len(fields))
	for dec.More() {
		key, _ := dec.Token() // valid JSON object keys are strings
		name := key.(string)
		want, ok := fields[name]
		if !ok || seen[name] {
			return fmt.Errorf("unknown or duplicate World field %q", name)
		}
		seen[name] = true
		value, err := dec.Token()
		var got string
		switch v := value.(type) {
		case json.Number:
			got = "int64"
			_, err = v.Int64()
		case string:
			got = "string"
		case bool:
			got = "bool"
		}
		if err != nil || got != want {
			return fmt.Errorf("expected %s for World.%s", want, name)
		}
	}
	if len(seen) != len(fields) {
		return errors.New("missing World fields")
	}
	return nil
}

// encoding/json otherwise replaces invalid UTF-8 and lone UTF-16 surrogates
// with U+FFFD. json.Valid guarantees the length and hex syntax of each escape.
func validWorldJSON(raw []byte) bool {
	if !json.Valid(raw) || !utf8.Valid(raw) {
		return false
	}
	for {
		i := bytes.IndexByte(raw, '\\')
		if i < 0 {
			return true
		}
		if raw[i+1] != 'u' {
			raw = raw[i+2:]
			continue
		}
		u, _ := strconv.ParseUint(string(raw[i+2:i+6]), 16, 16)
		raw = raw[i+6:]
		if utf16.IsSurrogate(rune(u)) {
			if !bytes.HasPrefix(raw, []byte(`\u`)) {
				return false
			}
			v, _ := strconv.ParseUint(string(raw[2:6]), 16, 16)
			if utf16.DecodeRune(rune(u), rune(v)) == utf8.RuneError {
				return false
			}
			raw = raw[6:]
		}
	}
}
