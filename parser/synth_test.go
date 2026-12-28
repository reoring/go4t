package parser_test

import (
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/parser"
)

func TestSynthSignature(t *testing.T) {
	const source = `package synth
// synth func ignored() Bool
  synth func synth(
    café Bool,
  ) Bool // target
law identity(synth Bool) { synth == synth }
`
	if file, err := parser.Parse(source); file != nil || err == nil || !strings.Contains(err.Error(), "3:3: unresolved synth func; run go4t synth first") {
		t.Fatalf("ordinary parse = %v, %v", file, err)
	}
	file, err := parser.ParseSynth(source)
	if err != nil {
		t.Fatal(err)
	}
	if file.Source != source || len(file.Comments) != 2 || len(file.Decls) != 2 {
		t.Fatalf("parsed file = %+v", file)
	}
	target := file.Decls[0].(*ast.FuncDecl)
	if target.Name != "synth" || target.Pos != (ast.Pos{Line: 3, Col: 3}) || target.End != (ast.Pos{Line: 5, Col: 9}) || target.Body != nil || target.Extern != nil {
		t.Fatalf("target = %+v", target)
	}
	if target.Params[0].Name != "café" || target.Params[0].Type.GetPos() != (ast.Pos{Line: 4, Col: 10}) || target.Ret.GetEnd() != target.End {
		t.Fatalf("signature = %+v", target)
	}
}

func TestSynthIsContextual(t *testing.T) {
	file := parse(t, `package synth
func synth(synth Bool) Bool { synth }
law identity(x Bool) { synth(x) == x }`)
	if file.Decls[0].(*ast.FuncDecl).Body == nil {
		t.Fatal("ordinary function named synth lost its body")
	}
	for _, declaration := range []string{"synth func f() Bool { true }", "func f() Bool", "synth f() Bool", "synth\nfunc f() Bool"} {
		if _, err := parser.ParseSynth("package p\n" + declaration); err == nil {
			t.Errorf("accepted %q", declaration)
		}
	}
}
