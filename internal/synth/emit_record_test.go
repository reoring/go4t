package synth

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/parser"
)

func TestEmitRecordIntent(t *testing.T) {
	// As in the recipe, the supplied types and target can follow the laws.
	source := strings.Replace(observation, "package webapp\n", "package webapp\n"+waits+maintain, 1)
	table, out := emitLibrary(t, source)
	again, err := Emit(table)
	if err != nil || !bytes.Equal(out, again) || table.Target.Body != nil || table.File.Source != source {
		t.Fatalf("emitted source or original contract changed: %v\n%s\n%s", err, out, again)
	}
	file, err := parser.Parse(string(out))
	if err != nil {
		t.Fatal(err)
	}
	var projections []string
	var proofs int
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.TypeDecl:
			if d.Name == "Observation" && !d.Shorthand {
				t.Fatalf("lost record shorthand:\n%s", out)
			}
		case *ast.FuncDecl:
			if len(d.Params) != 1 || d.Params[0].Name != "o" || d.Params[0].Type.(*ast.TypeName).Name != "Observation" {
				t.Fatalf("changed signature:\n%s", out)
			}
			ast.Walk(d.Body, func(n ast.Node) {
				if m, ok := n.(*ast.Match); ok {
					f := m.Scrut.(*ast.Field)
					projections = append(projections, f.X.(*ast.Ident).Name+"."+f.Name)
				}
			})
		case *ast.ProofDecl:
			proofs++
			m := d.Body.(*ast.TMatch)
			if m.Var.Name != d.Params[0].Name || len(m.Arms) != 1 || m.Arms[0].Pat.(*ast.PCtor).Name != "Observation" {
				t.Fatalf("wrong constructor split for %s:\n%s", d.Name, out)
			}
			// All decisions on the applicable path are pinned. Other fields
			// (for example readiness during suspension) need no refinement.
			if _, ok := m.Arms[0].Body.(*ast.TRefl); !ok {
				t.Fatalf("redundant split for %s:\n%s", d.Name, out)
			}
		}
	}
	if proofs != 4 || !slices.Equal(projections, []string{"o.suspended", "o.databaseReady", "o.secretReady"}) {
		t.Fatalf("unexpected proof or decision tree:\n%s", out)
	}
}

func TestEmitRecordEnumAndSingleton(t *testing.T) {
	_, out := emitLibrary(t, colorRecord)
	file, err := parser.Parse(string(out))
	if err != nil {
		t.Fatal(err)
	}
	if d := file.Decls[0].(*ast.TypeDecl); d.Shorthand || d.Ctors[0].Name != "Seen" {
		t.Fatalf("changed explicit constructor:\n%s", out)
	}
	for _, decl := range file.Decls {
		proof, ok := decl.(*ast.ProofDecl)
		if !ok {
			continue
		}
		arm := proof.Body.(*ast.TMatch).Arms[0]
		pat := arm.Pat.(*ast.PCtor)
		if pat.Name != "Seen" || len(pat.Args) != 4 {
			t.Fatalf("lost constructor or singleton fields:\n%s", out)
		}
		used := map[string]bool{"field0": true, "field1": true, "field2": true}
		for _, arg := range pat.Args {
			name := arg.(*ast.PVar).Name
			if used[name] {
				t.Fatalf("captured %s:\n%s", name, out)
			}
			used[name] = true
		}
		colors := arm.Body.(*ast.TMatch)
		if colors.Var.Name != pat.Args[1].(*ast.PVar).Name || len(colors.Arms) != 3 {
			t.Fatalf("wrong refinement:\n%s", out)
		}
		for _, a := range colors.Arms {
			if _, ok := a.Body.(*ast.TRefl); !ok {
				t.Fatalf("split pinned or irrelevant field:\n%s", out)
			}
		}
	}
	// A singleton copied on the right still needs a constructor split, even
	// though neither it nor the guard appears in the constant decision.
	emitLibrary(t, `package token
type Token = Only
type Input = {ready: Bool, tag: Token}
synth func token(x Input) Token
law copy(t Input) requires !t.ready { token(t) == t.tag }
`)
}

const chooseBit = `package bits
type Bits = {a: Bool, b: Bool}
synth func choose(r Bits) Bool
law yes(v Bits) requires v.a { choose(v) == v.a }
law no(v Bits) requires !v.a { choose(v) == v.b }
`

func TestEmitRecordGuardPaths(t *testing.T) {
	// A field with the target's name isn't a binder. Each sign of that field
	// selects a different copy; neither theorem needs to inspect the other one.
	_, out := emitLibrary(t, `package paths
type Choice = Yes | No deriving Eq
type Input = {pick: Bool, left: Choice, right: Choice} deriving Eq
synth func pick(v Input) Choice
law left(r Input) requires !r.pick { pick(r) == r.left }
law right(r Input) requires r.pick { pick(r) == r.right }
`)
	file, err := parser.Parse(string(out))
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range file.Decls {
		p, ok := decl.(*ast.ProofDecl)
		if !ok {
			continue
		}
		arm := p.Body.(*ast.TMatch).Arms[0]
		index := 1
		if p.Name == "right" {
			index = 2
		}
		want := arm.Pat.(*ast.PCtor).Args[index].(*ast.PVar).Name
		split := arm.Body.(*ast.TMatch)
		if split.Var.Name != want {
			t.Fatalf("wrong field under %s guard:\\n%s", p.Name, out)
		}
		for _, a := range split.Arms {
			if _, ok := a.Body.(*ast.TRefl); !ok {
				t.Fatalf("unnecessary refinement under %s guard:\\n%s", p.Name, out)
			}
		}
	}
}

func TestEmitRecordAuthoredProofs(t *testing.T) {
	const authored = `law explicit(x Bits) requires x.a { choose(x) == true } proof { refl }
law separate(x Bits) requires !x.a { choose(x) == x.b }
proof separate(y) { match y { Bits(a, b) => match b } }
law split(x Bits) requires x.a { choose(x) == true } proof {
  match x { Bits(false, _) => absurd; Bits(true, _) => refl }
}
`
	_, out := emitLibrary(t, chooseBit+authored)
	file, err := parser.Parse(string(out))
	if err != nil {
		t.Fatal(err)
	}
	inline := file.Decls[7].(*ast.ProofDecl)
	separate := file.Decls[9].(*ast.ProofDecl)
	if _, ok := inline.Body.(*ast.TRefl); !ok || !inline.Inline || separate.Inline || separate.Params[0].Name != "y" {
		t.Fatalf("changed authored proof:\n%s", out)
	}
	broken := strings.Replace(chooseBit+authored, "proof { refl }", "proof { absurd }", 1)
	table, err := Analyze(broken)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := Emit(table); out != nil || err == nil || !strings.Contains(err.Error(), "UNKNOWN: checking emitted proofs") || !strings.Contains(err.Error(), "absurd") {
		t.Fatalf("repaired bad proof: %v\n%s", err, out)
	}
}

func TestEmitRecordMutants(t *testing.T) {
	table, out := emitLibrary(t, chooseBit)
	for _, tc := range []struct {
		name, diagnostic string
		change           func(*ast.File)
	}{
		{"swap Bool fields", "statement preservation", func(f *ast.File) {
			names := f.Decls[0].(*ast.TypeDecl).Ctors[0].FieldNames
			names[0], names[1] = names[1], names[0]
		}},
		{"change field type", "statement preservation", func(f *ast.File) {
			f.Decls[0].(*ast.TypeDecl).Ctors[0].Fields[0].(*ast.TypeName).Name = "Int"
		}},
		{"change constructor", "statement preservation", func(f *ast.File) {
			d := f.Decls[0].(*ast.TypeDecl)
			d.Shorthand, d.Ctors[0].Name = false, "Pair"
		}},
		{"change shorthand", "statement preservation", func(f *ast.File) {
			f.Decls[0].(*ast.TypeDecl).Shorthand = false
		}},
		{"change binder", "statement preservation", func(f *ast.File) {
			f.Decls[2].(*ast.LawDecl).Params[0].Name = "other"
		}},
		{"change receiver", "statement preservation", func(f *ast.File) {
			f.Decls[2].(*ast.LawDecl).RHS.(*ast.Field).X.(*ast.Ident).Name = "r"
		}},
		{"change field path", "statement preservation", func(f *ast.File) {
			f.Decls[4].(*ast.LawDecl).RHS.(*ast.Field).Name = "a"
		}},
		{"change guard path", "statement preservation", func(f *ast.File) {
			f.Decls[2].(*ast.LawDecl).Requires.(*ast.Field).Name = "b"
		}},
		{"remove guard", "statement preservation", func(f *ast.File) {
			f.Decls[2].(*ast.LawDecl).Requires = nil
		}},
		{"change branch", "stuck normal forms differ", func(f *ast.File) {
			f.Decls[1].(*ast.FuncDecl).Body.Result.(*ast.Match).Arms[1].Body = &ast.BoolLit{Value: false}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := parser.Parse(string(out))
			if err != nil {
				t.Fatal(err)
			}
			tc.change(f)
			err = checkCandidate(table.File, format.File(f), table.rules)
			if err == nil || !strings.Contains(err.Error(), "UNKNOWN") || !strings.Contains(err.Error(), tc.diagnostic) {
				t.Fatalf("got %v, want UNKNOWN with %q", err, tc.diagnostic)
			}
		})
	}
}

func TestEmitRecordExpandedNodeLimit(t *testing.T) {
	// One row, one decision literal. Even a shared constructor pattern must
	// be charged for every occurrence printed in the generated proof scripts.
	var source strings.Builder
	fmt.Fprintf(&source, "package p\ntype Token = Only\ntype Record = {%s}\nsynth func f(r Record) Bool\n", recordFields(512, "Token"))
	for i := range 256 {
		fmt.Fprintf(&source, "law l%d(x Record) { f(x) == true }\n", i)
	}
	table, err := Analyze(source.String())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := Emit(table); out != nil || err == nil || !strings.Contains(err.Error(), "UNKNOWN: generated node limit exceeded") {
		t.Fatalf("got %d bytes and %v", len(out), err)
	}
}
