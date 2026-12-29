package composition

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/internal/induction"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

// A proof plan for these fixtures, not a new source language. A dependency
// names another obligation on the SAME model, never an external assumption.
type part struct {
	predicate string
	reliesOn  []string
}

func conjunction(names []string) string {
	return strings.Join(names, "(s) && ") + "(s)"
}

// Each part must hold initially and survive every event, including events
// owned by other writers. Only the pre-state can use a peer's guarantee.
func split(t *testing.T, model string, plan []part) string {
	t.Helper()
	data, err := os.ReadFile(model)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"model.gt": data}
	sys, err := induction.Load(files, "safe", nil, "composition-poc")
	if err != nil {
		t.Fatal(err)
	}
	var src strings.Builder
	fmt.Fprintf(&src, "package %s\n", sys.Package)
	var all []string
	covered := map[string]bool{}
	for _, p := range plan {
		if covered[p.predicate] {
			t.Fatalf("duplicate obligation %s", p.predicate)
		}
		covered[p.predicate] = true
		all = append(all, p.predicate)
	}
	for _, p := range plan {
		for _, dep := range p.reliesOn {
			if !covered[dep] {
				return "undischarged: " + dep
			}
		}
		pre := conjunction(append([]string{p.predicate}, p.reliesOn...))
		fmt.Fprintf(&src, "law base_%s() { %s(initial()) } proof { refl }\n", p.predicate, p.predicate)
		fmt.Fprintf(&src, "law keep_%s(s State, e Event) requires %s { %s(step(s, e)) } proof { refl }\n", p.predicate, pre, p.predicate)
	}
	fmt.Fprintf(&src, "law systemGoal(s State) requires %s { safe(s) } proof { refl }\n", conjunction(all))
	if sys.Program.Funcs["safeStep"] != nil {
		fmt.Fprintf(&src, "law effectGoal(s State, e Event) requires %s { safeStep(s, e) } proof { refl }\n", conjunction(all))
	}

	// Ask the existing planner for tactics, then check the serialized laws
	// from scratch with no generated sibling available as an implicit lemma.
	compile := func(text string) (*ast.File, *types.Program) {
		f, err := parser.Parse(text)
		if err != nil {
			t.Fatal(err)
		}
		f.Name = sys.ProofFile
		entry := sys.Modules[len(sys.Modules)-1]
		entry.Files = []*ast.File{entry.Files[0], f}
		prog, err := types.Check(sys.Modules)
		if err != nil {
			t.Fatal(err)
		}
		return f, prog
	}
	file, program := compile(src.String())
	names := map[string]bool{}
	branches := 0
	for _, d := range file.Decls {
		proof, ok := d.(*ast.ProofDecl)
		if !ok {
			continue
		}
		names[proof.Name] = true
		if strings.HasPrefix(proof.Name, "base_") {
			continue
		}
		body, n, failure := laws.SuggestInductiveProof(program, proof.Name, "_field")
		branches += n
		if failure != nil {
			t.Log(failure)
			if laws.IsFuelFailure(failure) {
				return "BOUNDED: " + proof.Name
			}
			return proof.Name
		}
		proof.Body = body
	}
	expected := 2*len(plan) + 1
	if sys.Program.Funcs["safeStep"] != nil {
		expected++
	}
	if len(names) != expected {
		t.Fatal("missing proof obligation")
	}
	files[sys.ProofFile] = format.File(file)
	_, checked := compile(string(files[sys.ProofFile]))
	if failures := laws.CheckIndependent(checked, names); len(failures) > 0 {
		if laws.IsFuelFailure(failures[0]) {
			t.Fatal(failures[0])
		}
		for name := range names {
			law := checked.Laws[name]
			if d := failures[0]; d.File == sys.ProofFile && d.Pos.Line >= law.Decl.Pos.Line && d.Pos.Line <= law.Proof.Decl.End.Line {
				t.Log(d)
				return name
			}
		}
		t.Fatal(failures[0])
	}
	if _, err := induction.Load(files, "safe", nil, "composition-poc"); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: %v, %d events, %d laws checked independently and jointly, %d search branches", model, all, len(sys.Events), len(names), branches)
	return ""
}
