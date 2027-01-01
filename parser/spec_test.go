package parser_test

import (
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/parser"
)

func TestSpecDocument(t *testing.T) {
	const src = `package any
// spec ignored() Int { result == 42 }
synth any func choose(left Int, right Int) Int
spec choose(右 Int, 左 Int) Int {
  右 < 左 => result == 左; 右 >= 左 => result == 右 // same line
}`
	f, request, err := parser.ParseDocument(src)
	if err != nil || !request || f.Source != src || len(f.Decls) != 2 || len(f.Comments) != 2 {
		t.Fatalf("document: %v, request=%v, %v", f, request, err)
	}
	fn := f.Decls[0].(*parser.AnyDecl)
	spec := f.Decls[1].(*parser.SpecDecl)
	if fn.Name != "choose" || fn.Body != nil || spec.Body != nil || len(spec.Clauses) != 2 || spec.End != (ast.Pos{Line: 6, Col: 2}) {
		t.Fatalf("signature or clauses lost: %+v, %+v", fn, spec)
	}
	c := spec.Clauses[0]
	if c.Pos != (ast.Pos{Line: 5, Col: 3}) || c.End != (ast.Pos{Line: 5, Col: 23}) || c.Guard.(*ast.Binary).Op != "<" || c.Predicate.(*ast.Binary).L.GetPos().Col != 12 {
		t.Fatalf("wrong clause or rune offsets: %+v", c)
	}
	if file, err := parser.Parse(src); err == nil || file != nil {
		t.Fatal("ordinary parser accepted unresolved definition")
	}
}

func TestSpecContextAndErrors(t *testing.T) {
	const normal = `package spec
func spec(any Int) Int { any }
func any(result Int) Int { spec(result) }
law result(x Int) { any(x) == x }`
	if f, request, err := parser.ParseDocument(normal); err != nil || request || len(f.Decls) != 3 {
		t.Fatalf("contextual names changed ordinary syntax: %v %v", request, err)
	}
	for _, src := range []string{
		"spec f(x Int) Int {}", "spec f(x Int) Int { x > 0 => }", "spec f(x Int) Int { x => y => result }",
		"spec f(x Int) Int { result == x", "spec f(x Int) Int { result == x; # }",
		"package p\nsynth any func f(x Int) Int { x }", "package p\nsynth any func f(x Int) Int\nlaw bad(x Int) { # }",
	} {
		f, request, err := parser.ParseDocument(src)
		if err == nil || f != nil || !request || strings.Contains(src, "#") && !strings.Contains(err.Error(), "unexpected character") {
			t.Errorf("malformed input %q: file=%v request=%v err=%v", src, f, request, err)
		}
	}
	if f, request, err := parser.ParseDocument(`package p; func spec(x Int) Int { # }`); f != nil || request || err == nil {
		t.Fatal("a broken ordinary file was reclassified")
	}
}
