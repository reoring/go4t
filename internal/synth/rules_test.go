package synth

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/parser"
)

const groupedBits = `package bits
type Bits = {a: Bool, b: Bool}
synth func choose(r Bits) Bool
`

func TestGroupedMixedLawsAndProofs(t *testing.T) {
	const source = groupedBits + `//go4t:fact choose.a = x.ready
proof yes(renamed) { refl }
// one comment for the group
rules choose(v Bits) { // header
  yes: v.a => true // positive
  // applies to both rows
  when !v.a { // negative
    // true branch
    copy: v.b => v.b
    no: !v.b => false
  }
}
law agree(other Bits) requires other.a { choose(other) == true } proof { refl }
`
	table, out := emitLibrary(t, source)
	if !slices.Equal(table.Results, []string{"false", "true", "true", "true"}) {
		t.Fatalf("decisions: %v", table.Results)
	}
	file, err := parser.Parse(string(out))
	if err != nil {
		t.Fatal(err)
	}
	if table.File.Source != source || len(table.File.Comments) != 7 || !slices.EqualFunc(table.File.Comments, file.Comments, func(x, y ast.Comment) bool { return x.Text == y.Text }) {
		t.Fatalf("lost, duplicated or reordered comments:\n%s", out)
	}
	var names []string
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.LawDecl:
			names = append(names, d.Name)
			if d.Name == "copy" {
				if len(d.RequiresClauses) != 2 || d.RequiresClauses[0].(*ast.Unary).X.(*ast.Field).Name != "a" || d.RequiresClauses[1].(*ast.Field).Name != "b" || d.Params[0].Name != "v" || d.LHS.(*ast.Call).Args[0].(*ast.Ident).Name != "v" {
					t.Fatalf("changed binder or guard path:\n%s", out)
				}
			}
		case *ast.ProofDecl:
			if d.Name == "yes" && (d.Inline || d.Params[0].Name != "renamed") {
				t.Fatalf("replaced explicit proof:\n%s", out)
			}
		}
	}
	if !slices.Equal(names, []string{"yes", "copy", "no", "agree"}) {
		t.Fatalf("changed statements: %v", names)
	}
	broken := strings.Replace(source, "proof yes(renamed) { refl }", "proof yes(renamed) { absurd }", 1)
	table, err = Analyze(broken)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := Emit(table); out != nil || err == nil || !strings.Contains(err.Error(), "UNKNOWN: checking emitted proofs") || !strings.Contains(err.Error(), "absurd") || !strings.Contains(err.Error(), "source row yes: v.a => true") || !strings.Contains(err.Error(), "expanded: law yes(v Bits)") {
		t.Fatalf("expected the original failed proof and its row, got %v\n%s", err, out)
	}
}

func TestGroupedEnumCopies(t *testing.T) {
	const source = `package colors
rules choose(o Input) {
  when o.ready {
    copy: o.ready && o.ready => o.color
  }
  off: !o.ready => Blue
}
type Input = Seen{tag: Token, color: Color, ready: Bool}
type Token = Only
type Color = Grey | Blue | Amber
synth func choose(v Input) Color
`
	table, _ := emitLibrary(t, source)
	if !slices.Equal(table.Results, []string{"Blue", "Grey", "Blue", "Blue", "Blue", "Amber"}) {
		t.Fatalf("enum decisions: %v", table.Results)
	}
}

func TestGroupedScopeAndRejections(t *testing.T) {
	for _, tc := range []struct{ group, diagnostic string }{
		{"rules other(v Bits) { bad: v.a => true }", "must call choose directly"},
		{"rules choose(choose Bits) { bad: choose.a => true }", "shadows the synthesis target"},
		{"rules choose(v Bool) { bad: v.a => true }", "type mismatch: expected Bits, got Bool"},
		{"rules choose(v Missing) { bad: v.a => true }", "unknown type Missing"},
		{"rules choose(v Bits) { bad: r.a => true }", "unknown identifier r"},
		{"rules choose(v Bits) { when r.b { bad: v.a => true } }", "unknown identifier r"},
		{"rules choose(v Bits) { bad: v.b => r.b }", "unknown identifier r"},
		{"rules choose(v Bits) { bad: v.c => true }", "unknown field c"},
		{"rules choose(v Bits) { bad: v.a => v.c }", "unknown field c"},
		{"rules choose(v Bits) { bad: true => false }", "UNSUPPORTED"},
		{"rules choose(v Bits) { bad: v.a || v.b => false }", "UNSUPPORTED"},
		{"rules choose(v Bits) { bad: !!v.a => false }", "UNSUPPORTED"},
		{"rules choose(v Bits) { bad: v.a => !v.b }", "UNSUPPORTED"},
		{"rules choose(v Bits) { bad: v.a => choose(v) }", "UNSUPPORTED"},
		{"rules choose(v Bits) { bad: v.a => false; bad: !v.a => true }", "duplicate law bad"},
		{"rules choose(v Bits) { bad: v.a => false }; law bad(t Bits) { choose(t) == false }", "duplicate law bad"},
		{"rules choose(v Bits) { bad: v.a => false }; proof bad(x) { sample(2) }", "sample(N) is not a checked proof"},
		{"rules choose(v Bits) { bad: v.a => false }; proof bad() { refl }", "want 1 parameters, got 0"},
	} {
		t.Run(tc.group, func(t *testing.T) { rejectAnalysis(t, groupedBits+tc.group, tc.diagnostic, "expanded: law bad") })
	}
	rejectAnalysis(t, "package p\nsynth func f(x Bool) Bool\nrules f(v Bool) { rule: v => true }", "UNSUPPORTED", "single finite record target")
	rejectAnalysis(t, groupedBits+`rules choose(v Bits) {
  when v.a {
    when v.b {
      impossible: !v.a => false
    }
  }
}`, "requires can never hold", "contradictory guard on v.a", "7:7-", "source row impossible: !v.a => false", "when 5:3-", "when 6:5-", "expanded: law impossible(v Bits)", "requires v.a\n  requires v.b\n  requires !v.a")
}

func TestGroupedConflictBeforeGap(t *testing.T) {
	rejectAnalysis(t, groupedBits+`rules choose(v Bits) {
  yes: v.a => true
  when v.a {
    no: !v.b => false
  }
}`, "5:3: CONFLICT", "7:5: law no", "source row yes: v.a => true", "source row no: !v.b => false", "r.a = true, r.b = false")
}

func TestGroupedPreflightLimits(t *testing.T) {
	const group = `rules f(v R) {
  yes: v.x0 => true
  no: !v.x0 => false
  yesAgain: v.x0 && v.x1 => true
  noAgain: !v.x0 && v.x1 => false
}`
	header := "package p\ntype R = {" + recordFields(14, "Bool") + "}\nsynth func f(r R) Bool\n"
	a, err := resolveContract(header + group)
	if err != nil {
		t.Fatal(err)
	}
	if a.instances != maxInstances {
		t.Fatalf("charged %d assignments", a.instances)
	}
	if err := a.solve(); err != nil {
		t.Fatal(err)
	}
	// The ordinary law conflicts with the first row. The complete assignment
	// budget has to be checked before either conflict or coverage analysis.
	rejectAnalysis(t, header+"law extra(v R) { f(v) == false }\n"+group, "UNKNOWN: ground assignment limit exceeded (65536)")
	var b strings.Builder
	b.WriteString(groupedBits + "rules choose(v Bits) { when " + strings.Repeat("v.a && ", 255) + "v.a {\n")
	for i := range 180 {
		fmt.Fprintf(&b, "row%d: v.b => true\n", i)
	}
	b.WriteString("}}")
	rejectAnalysis(t, b.String(), "UNKNOWN: expanded rule node limit exceeded (131072)")
}

func TestGroupedExpansionCorruption(t *testing.T) {
	// Both signs of a are already covered before the last, agreeing row.
	// Losing or changing it must fail even if the resulting table is unique.
	const source = groupedBits + `rules choose(v Bits) {
  yes: v.a => true
  no: !v.a => false
  when v.a { redundant: v.b => true }
}`
	for _, tc := range []struct {
		name   string
		mutate func(*ast.File, *ast.LawDecl)
	}{
		{"drop agreeing row", func(file *ast.File, _ *ast.LawDecl) { file.Decls = file.Decls[:len(file.Decls)-1] }},
		{"lose enclosing guard", func(_ *ast.File, law *ast.LawDecl) { law.Requires = law.RequiresClauses[1] }},
		{"change field in place", func(_ *ast.File, law *ast.LawDecl) { law.RequiresClauses[1].(*ast.Field).Name = "a" }},
		{"change result in place", func(_ *ast.File, law *ast.LawDecl) { law.RHS.(*ast.BoolLit).Value = false }},
		{"rename row", func(_ *ast.File, law *ast.LawDecl) { law.Name = "another" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file, err := parser.ParseSynth(source)
			if err != nil {
				t.Fatal(err)
			}
			rules, err := expandRules(file)
			if err != nil {
				t.Fatal(err)
			}
			tc.mutate(file, file.Decls[len(file.Decls)-1].(*ast.LawDecl))
			a, err := resolveExpanded(file, rules)
			if err != nil {
				t.Fatal(err)
			}
			if err := a.solve(); err == nil || !strings.Contains(err.Error(), "UNKNOWN") || !strings.Contains(err.Error(), "redundant") {
				t.Fatalf("damaged expansion accepted or misdiagnosed: %v", err)
			}
		})
	}
}
