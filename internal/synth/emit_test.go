package synth

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/parser"
)

func emitLibrary(t *testing.T, source string) (*Table, []byte) {
	t.Helper()
	table, err := Analyze(source)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Emit(table)
	if err != nil {
		t.Fatal(err)
	}
	return table, out
}

func TestEmitGuardedCases(t *testing.T) {
	table, out := emitLibrary(t, `package gate
// A guarded copy, with a different result outside the guard.
synth func allow(x Bool, y Bool, value Bool) Bool
law copy(x Bool, y Bool, v Bool) requires x && !y { allow(x, y, v) == v }
law blocked(x Bool, y Bool, v Bool)
  requires x
  requires y
{ allow(x, y, v) == false }
law disabled(x Bool, y Bool, v Bool) requires !x { allow(x, y, v) == x }
`)
	again, err := Emit(table)
	if err != nil || !bytes.Equal(out, again) || table.Target.Body != nil {
		t.Fatalf("emitting the same immutable table twice: %v\n%s\n%s", err, out, again)
	}
	file, err := parser.Parse(string(out))
	if err != nil {
		t.Fatal(err)
	}
	proofs := 0
	for _, decl := range file.Decls {
		if proof, ok := decl.(*ast.ProofDecl); ok {
			proofs++
			ast.Walk(proof.Body, func(n ast.Node) {
				if m, ok := n.(*ast.TMatch); ok && m.Var.Name == "x" {
					t.Fatalf("split a variable fixed by requires in %s", proof.Name)
				}
			})
		}
	}
	if proofs != 3 {
		t.Fatalf("missing checked proof scripts:\n%s", out)
	}
}

func TestEmitEnumAndAuthoredProofs(t *testing.T) {
	_, out := emitLibrary(t, `package colors
type Shade = Red | Blue | Green deriving Eq, Debug
proof constant(item) { match item }
synth func choose(ignored Bool, shade Shade) Shade
law keep(c Shade, b Bool) { choose(b, c) == c }
law constant(c Shade) { choose(false, c) == c }
law other(c Shade) { choose(true, c) == c } proof { match c }
`)
	file, err := parser.Parse(string(out))
	if err != nil {
		t.Fatal(err)
	}
	bare := 0
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			match := d.Body.Result.(*ast.Match)
			if match.Scrut.(*ast.Ident).Name != "shade" {
				t.Fatalf("redundant decision axis:\n%s", out)
			}
			for i, name := range []string{"Red", "Blue", "Green"} {
				arm := match.Arms[i]
				if arm.Pat.(*ast.PCtor).Name != name || arm.Body.(*ast.Ident).Name != name {
					t.Fatalf("wrong enum case %d:\n%s", i, out)
				}
			}
		case *ast.ProofDecl:
			if d.Name == "keep" {
				continue
			}
			m := d.Body.(*ast.TMatch)
			if !m.Bare || d.Inline != (d.Name == "other") || m.Var.Name != d.Params[0].Name {
				t.Fatalf("changed authored proof %s:\n%s", d.Name, out)
			}
			bare++
		}
	}
	if bare != 2 {
		t.Fatalf("missing authored proofs:\n%s", out)
	}
}

func TestEmitSingletonResultVariable(t *testing.T) {
	emitLibrary(t, `package token
type Token = Only
synth func token() Token
law any(t Token) { token() == t }
`)
}

func TestEmitRejectsMutants(t *testing.T) {
	table, out := emitLibrary(t, `package mode
type Mode = Off | On
synth func active(m Mode) Bool
law off() { active(Off) == false }
law on() { active(On) == true }
law extra(x Bool) requires x { active(On) == true }
law authored(b Bool) { active(Off) == false } proof { match b }
`)
	// Parse afresh for each mutant. The last two laws are redundant: removing
	// or weakening one of them would still leave a provable program.
	for _, tc := range []struct {
		name, diagnostic string
		change           func(*ast.File)
	}{
		{"wrong branch", "stuck normal forms differ", func(f *ast.File) {
			fn := f.Decls[1].(*ast.FuncDecl)
			fn.Body.Result.(*ast.Match).Arms[0].Body = &ast.BoolLit{Value: true}
		}},
		{"ill typed branch", "type checking emitted source", func(f *ast.File) {
			f.Decls[1].(*ast.FuncDecl).Body.Result = &ast.Ident{Name: "Off"}
		}},
		{"remove law and proof", "statement preservation", func(f *ast.File) {
			f.Decls = f.Decls[:len(f.Decls)-2]
		}},
		{"change equation", "statement preservation", func(f *ast.File) {
			f.Decls[6].(*ast.LawDecl).RHS = &ast.Ident{Name: "x"}
		}},
		{"drop guard", "statement preservation", func(f *ast.File) {
			f.Decls[6].(*ast.LawDecl).Requires = nil
		}},
		{"sample", "sample is not a proof", func(f *ast.File) {
			f.Decls[3].(*ast.ProofDecl).Body = &ast.TSample{Count: 1}
		}},
		{"replace explicit proof", "statement preservation", func(f *ast.File) {
			f.Decls[len(f.Decls)-1].(*ast.ProofDecl).Body = &ast.TRefl{}
		}},
		{"reorder enum", "statement preservation", func(f *ast.File) {
			ctors := f.Decls[0].(*ast.TypeDecl).Ctors
			ctors[0], ctors[1] = ctors[1], ctors[0]
		}},
		{"alter signature", "statement preservation", func(f *ast.File) {
			f.Decls[1].(*ast.FuncDecl).Params[0].Name = "other"
		}},
		{"add import", "statement preservation", func(f *ast.File) {
			f.Imports = []ast.Import{{Path: "std/list"}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file, err := parser.Parse(string(out))
			if err != nil {
				t.Fatal(err)
			}
			tc.change(file)
			err = checkCandidate(table.File, format.File(file), table.rules)
			if err == nil || !strings.Contains(err.Error(), "UNKNOWN") || !strings.Contains(err.Error(), tc.diagnostic) {
				t.Fatalf("got %v, want UNKNOWN with %q", err, tc.diagnostic)
			}
		})
	}
}

func TestEmitDoesNotRepairBadProof(t *testing.T) {
	table, err := Analyze(`package gate
synth func keep(v Bool) Bool
law identity(b Bool) { keep(b) == b } proof { absurd }
`)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Emit(table)
	if out != nil || err == nil || !strings.Contains(err.Error(), "UNKNOWN") || !strings.Contains(err.Error(), "absurd: the assumptions in this case are not contradictory") {
		t.Fatalf("got %s, %v; want original failed proof diagnostic and no output", out, err)
	}
}

func TestEmitExpandedNodeLimit(t *testing.T) {
	// Both products fit the analysis limits. A small decision and a shared
	// proof suffix must not hide the size of the expanded proof tree.
	var params, args []string
	for i := range 14 {
		name := fmt.Sprintf("x%d", i)
		params = append(params, name+" Bool")
		args = append(args, name)
	}
	sig := strings.Join(params, ", ")
	table, err := Analyze(fmt.Sprintf(`package many
synth func first(%s) Bool
law project(%s) { first(%s) == x0 }
`, sig, sig, strings.Join(args, ", ")))
	if err != nil {
		t.Fatal(err)
	}
	out, err := Emit(table)
	if out != nil || err == nil || !strings.Contains(err.Error(), "UNKNOWN: generated node limit exceeded") {
		t.Fatalf("got %d bytes, %v; want node limit and no output", len(out), err)
	}
}
