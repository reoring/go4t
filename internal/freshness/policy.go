package freshness

import (
	"fmt"
	"go/token"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

// Parse checks the original file, including its own laws, independently of any
// generated obligation. Bindings-only policies need the same checks as stable.
func Parse(source string) (*Policy, error) {
	file, sigs, err := checkSource(source)
	if err != nil {
		return nil, err
	}
	p := &Policy{Source: source, Bindings: Bindings{
		Observe:   make(map[string]Observation),
		Interfere: make(map[string]string),
		Require:   make(map[string][]Fact),
		Pure:      make(map[string]bool),
	}}
	d := directives{Policy: p, sigs: sigs, clocks: make(map[string]bool)}
	for _, comment := range file.Comments {
		text := strings.TrimSpace(strings.TrimPrefix(comment.Text, "//"))
		if line, ok := strings.CutPrefix(text, "go4t:"); ok {
			if err := d.add(line); err != nil {
				return nil, fmt.Errorf("%s: %w", comment.Pos, err)
			}
		}
	}
	return p, nil
}

// signatures maps public source names to the arity of World-only Bool
// functions. Use checked types (including alias expansion), not type spellings.
type signatures map[string]int

func checkSource(source string) (*ast.File, signatures, error) {
	file, err := parser.Parse(source)
	if err != nil {
		return nil, nil, err
	}
	file.Name = "policy.gt"
	if len(file.Imports) != 0 {
		return nil, nil, fmt.Errorf("%s: freshness policy must be a single file without imports", file.Imports[0].Pos)
	}
	mods, err := modules.LoadFiles([]*ast.File{file}, ".")
	if err != nil {
		return nil, nil, err
	}
	program, err := types.Check(mods)
	if err != nil {
		return nil, nil, err
	}
	sigs, err := policySignatures(program)
	if err != nil {
		return nil, nil, err
	}
	if failures := laws.CheckProgram(program); len(failures) != 0 {
		return nil, nil, failures[0]
	}
	return file, sigs, nil
}

func policySignatures(program *types.Program) (signatures, error) {
	entry := program.Modules[len(program.Modules)-1]
	world := program.DataTypes["World"]
	if world == nil || program.Owners[world.Name] != entry.Path || len(world.TParams) != 0 ||
		len(world.Ctors) != 1 || len(world.Ctors[0].FieldNames) == 0 {
		return nil, fmt.Errorf("freshness policy must declare a non-generic World record")
	}
	ctor := world.Ctors[0]
	fields := make(map[string]bool, len(ctor.FieldNames))
	for i, name := range ctor.FieldNames {
		export := mirrorName(name)
		if export == "" || fields[export] {
			return nil, fmt.Errorf("World field %q must have a distinct public Go name", name)
		}
		fields[export] = true
		switch types.Unalias(ctor.Fields[i]) {
		case types.Bool, types.Int, types.String:
		default:
			return nil, fmt.Errorf("World field %q must be Bool, Int or String", name)
		}
	}
	sigs := make(signatures)
functions:
	for _, decl := range entry.Files[0].Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if fn.Extern != nil {
			return nil, fmt.Errorf("%s: freshness policy cannot declare extern functions", fn.Pos)
		}
		name := program.ModuleNames[fn.Name]
		sig := program.Funcs[fn.Name].Scheme.Type
		if len(fn.TParams) != 0 || types.Unalias(sig.Ret) != types.Bool || mirrorName(name) == "" {
			continue
		}
		for _, param := range sig.Params {
			con, ok := types.Unalias(param).(*types.TCon)
			if !ok || con.Name != world.Name {
				continue functions
			}
		}
		sigs[name] = len(sig.Params)
	}
	return sigs, nil
}

// Check the exported spelling rather than rejecting go4t names that happen
// to be Go keywords. Private names cannot supply a replayable observation.
func mirrorName(name string) string {
	r, n := utf8.DecodeRuneInString(name)
	upper := unicode.ToUpper(r)
	if !unicode.IsLower(r) || !unicode.IsUpper(upper) {
		return ""
	}
	exported := string(upper) + name[n:]
	if !token.IsIdentifier(exported) {
		return ""
	}
	return exported
}

func (s signatures) predicate(name string) error {
	if s[name] != 1 {
		return fmt.Errorf("predicate %q must be a public function (World) Bool", name)
	}
	return nil
}

func (s signatures) relation(name string) error {
	if s[name] != 2 {
		return fmt.Errorf("relation %q must be a public function (World, World) Bool", name)
	}
	return nil
}

func (s signatures) obligation(o Obligation) error {
	if err := s.predicate(o.Fact.Name); err != nil {
		return err
	}
	return s.relation(o.Under)
}

func signed(name string) Fact {
	name, negated := strings.CutPrefix(name, "!")
	return Fact{Name: name, Negated: negated}
}

type directives struct {
	*Policy
	sigs   signatures
	clocks map[string]bool
}

func (d *directives) add(line string) error {
	args := strings.Fields(line)
	if len(args) < 2 || line != strings.TrimSpace(line) {
		return fmt.Errorf("invalid freshness directive //go4t:%s", line)
	}
	kind := args[0]
	if kind == "stable" {
		if len(args) != 4 || args[2] != "under" {
			return fmt.Errorf("expected //go4t:stable [!]predicate under relation")
		}
		o := Obligation{Fact: signed(args[1]), Under: args[3]}
		if err := d.sigs.obligation(o); err != nil {
			return err
		}
		if slices.Contains(d.Stable, o) {
			return fmt.Errorf("duplicate stable %s under %s", o.Fact, o.Under)
		}
		d.Stable = append(d.Stable, o)
		return nil
	}
	call := args[1]
	if err := d.checkCall(kind, call); err != nil {
		return err
	}
	switch {
	case kind == "observe" && (len(args) == 3 || len(args) == 4):
		obs := Observation{Fact: args[2]}
		if err := d.sigs.predicate(obs.Fact); err != nil {
			return err
		}
		if len(args) == 4 {
			obs.Clock = args[3]
			if obs.Clock == call {
				return fmt.Errorf("observation %s cannot be its own clock", call)
			}
			if err := d.checkCall("clock", obs.Clock); err != nil {
				return err
			}
			d.clocks[obs.Clock] = true
		}
		d.Observe[call] = obs
	case kind == "interfere" && len(args) == 3:
		if err := d.sigs.relation(args[2]); err != nil {
			return err
		}
		d.Interfere[call] = args[2]
	case kind == "require" && len(args) == 3:
		fact := signed(args[2])
		if err := d.sigs.predicate(fact.Name); err != nil {
			return err
		}
		for _, other := range d.Require[call] {
			if other.Name == fact.Name {
				return fmt.Errorf("duplicate or conflicting requirement for %s on %s", fact.Name, call)
			}
		}
		d.Require[call] = append(d.Require[call], fact)
	case kind == "pure" && len(args) == 2:
		d.Pure[call] = true
	default:
		return fmt.Errorf("invalid freshness directive //go4t:%s", line)
	}
	return nil
}

// ValidCall accepts the same local functions and receiver methods as the Go analyzer.
func ValidCall(call string) bool {
	name, method, qualified := strings.Cut(call, ".")
	return token.IsIdentifier(name) && name != "_" && (!qualified || token.IsIdentifier(method) && method != "_")
}

// Clocks may be shared. Only a consumer can also be an interference: it
// requires the facts on entry and changes the world on return.
func (d *directives) checkCall(kind, call string) error {
	if !ValidCall(call) {
		return fmt.Errorf("invalid Go call %q: expected function or Receiver.Method", call)
	}
	if d.Pure[call] || d.Observe[call].Fact != "" ||
		d.clocks[call] && kind != "clock" ||
		d.Interfere[call] != "" && kind != "require" ||
		len(d.Require[call]) != 0 && kind != "require" && kind != "interfere" {
		return fmt.Errorf("duplicate or conflicting %s binding for %s", kind, call)
	}
	return nil
}
