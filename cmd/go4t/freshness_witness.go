package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	goast "go/ast"
	goparser "go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	runtimefs "github.com/reoring/go4t"
	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/internal/freshness"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
)

// stabilityWitness runs the original policy, not the attempted proof. A finite
// product can refute the law but cannot discharge it, even for a Bool-only World.
func stabilityWitness(p *freshness.Policy, o freshness.Obligation, replay []json.RawMessage, timeout time.Duration) (verify.Report, error) {
	var report verify.Report
	if p == nil || timeout <= 0 {
		return report, errors.New("expected a freshness policy and a positive timeout")
	}
	if replay != nil && len(replay) != 2 {
		return report, errors.New("expected exactly two World inputs for replay")
	}
	file, err := parser.Parse(p.Source)
	if err != nil {
		return report, err
	}
	// Match source names before module renaming: a missing f must not bind
	// to an unrelated fFn when resolving export collisions below.
	for _, name := range [...]string{o.Fact.Name, o.Under} {
		if !slices.ContainsFunc(file.Decls, func(d ast.Decl) bool {
			fn, ok := d.(*ast.FuncDecl)
			return ok && fn.Name == name
		}) {
			return report, fmt.Errorf("unknown stability function %q", name)
		}
	}
	file.Name = "policy.gt"
	files, err := modules.LoadFiles([]*ast.File{file}, ".")
	if err != nil {
		return report, err
	}
	program, err := types.Check(files)
	if err != nil {
		return report, err
	}
	module, err := prepareBuildModule("")
	if err != nil {
		return report, err
	}
	defer module.close()
	if err := module.checkForeign(program); err != nil {
		return report, err
	}
	generated, err := codegen.GenerateInDir(program, "candidate", module.dir, codegen.Options{})
	if err != nil {
		return report, err
	}
	driver, err := stabilityDriver(generated["go4t_export.go"], o, replay)
	if err != nil {
		return report, err
	}
	if err := runtimefs.WriteEngines(filepath.Join(module.dir, "go4t")); err != nil {
		return report, err
	}
	if err := writePackage(module.dir, "candidate", generated); err != nil {
		return report, err
	}
	opts := verificationOptions{limits: verify.Limits{Timeout: timeout}}
	if replay == nil {
		// Try adjacent 0 -> 1 before larger jumps. Bool is intrinsic to finite.
		opts.engine = "finite"
		opts.domain = verify.Domain{Ints: []int64{0, 1, -1}, Strings: []string{"", "a", "b"}, Limit: 100000}
	}
	report, err = opts.executeVerification(module, driver, nil, nil, generated, "")
	if replay == nil && report.Verdict == verify.Exhaustive {
		report.Verdict = verify.Unknown
		report.Reason = "no counterexample in the finite World domain"
	}
	return report, err
}

func stabilityDriver(src []byte, o freshness.Obligation, replay []json.RawMessage) (string, error) {
	// Read the public ABI: a colliding function gets an Fn suffix, and replay
	// keys must be the exact exported field names, not case-folded aliases.
	file, err := goparser.ParseFile(token.NewFileSet(), "go4t_export.go", src, goparser.SkipObjectResolution)
	if err != nil {
		return "", err
	}
	functions := make(map[string]bool)
	var world *goast.StructType
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *goast.FuncDecl:
			if d.Recv == nil {
				functions[d.Name.Name] = true
			}
		case *goast.GenDecl:
			for _, spec := range d.Specs {
				if t, ok := spec.(*goast.TypeSpec); ok && t.Name.Name == "World" {
					world, _ = t.Type.(*goast.StructType)
				}
			}
		}
	}
	if world == nil {
		return "", errors.New("expected an exported World record")
	}
	export := func(name string) string {
		n := exportName(name)
		if !functions[n] {
			n += "Fn"
		}
		return n
	}
	predicate, relation := export(o.Fact.Name), export(o.Under)
	if !functions[predicate] || !functions[relation] {
		return "", fmt.Errorf("expected exported predicate %q and relation %q", o.Fact.Name, o.Under)
	}
	negate := ""
	if o.Fact.Negated {
		negate = "!"
	}
	var b strings.Builder
	b.WriteString(driverHead)
	fmt.Fprintf(&b, `import "github.com/reoring/go4t/verify/finite"
func fact(w candidate.World) bool { return %scandidate.%s(w) }
func stable(old, next candidate.World) bool {
 return !fact(old) || !candidate.%s(old, next) || fact(next)
}
func main() {
`, negate, predicate, relation)
	if replay == nil {
		b.WriteString(`var domain verify.Domain
 if err := json.NewDecoder(os.Stdin).Decode(&domain); err != nil { panic(err) }
 result := finite.Compare(func(candidate.World, candidate.World) bool { return true }, stable, domain)
`)
	} else {
		fields := make(map[string]string)
		for _, field := range world.Fields.List {
			typ, ok := field.Type.(*goast.Ident)
			if !ok || (typ.Name != "int64" && typ.Name != "string" && typ.Name != "bool") {
				return "", errors.New("World replay requires Int, Bool or String fields")
			}
			for _, name := range field.Names {
				fields[name.Name] = typ.Name
			}
		}
		// finite.Replay accepts scalar arguments only. Close over the typed
		// pair to reuse its one-shot comparison and panic handling.
		for i, raw := range replay {
			fmt.Fprintf(&b, " w%d := candidate.World{", i)
			if err := writeWorldFields(&b, fields, raw); err != nil {
				return "", fmt.Errorf("replay input %d: %w", i, err)
			}
			b.WriteString("}\n")
		}
		b.WriteString(`result := finite.Replay(func() bool { return true }, func() bool { return stable(w0, w1) }, nil)
 if result.Verdict == verify.Counterexample { result.Inputs = []any{w0, w1} }
`)
	}
	// World is a record, not a sum: no extra $type member in the replay data.
	b.WriteString(" if err := json.NewEncoder(os.Stdout).Encode(result); err != nil { panic(err) }\n}\n")
	return b.String(), nil
}

// Decoding directly into a struct silently accepts missing, duplicate and
// null fields. Only emit typed scalar literals from a complete, exact object.
func writeWorldFields(b *strings.Builder, fields map[string]string, raw json.RawMessage) error {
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
			value, err = v.Int64()
		case string:
			got = "string"
		case bool:
			got = "bool"
		}
		if err != nil || got != want {
			return fmt.Errorf("expected %s for World.%s", want, name)
		}
		fmt.Fprintf(b, "%s: %#v,", name, value)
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
