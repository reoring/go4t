package laws

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/parser"
)

// Check the actual published form, not the planner's internal branch state.
func checkSymbolicSuggestion(t *testing.T, source string, events ...string) ast.Tactic {
	t.Helper()
	p := loadSource(t, source)
	original := p.Proofs["preserve"].Decl.Body
	body, branches, failure := SuggestSymbolicProof(context.Background(), p, "preserve", "_field")
	if failure != nil {
		t.Fatalf("after %d branches: %v", branches, failure)
	}
	if p.Proofs["preserve"].Decl.Body != original {
		t.Fatal("planner changed the checked draft")
	}
	if len(events) != 0 {
		m, ok := body.(*ast.TMatch)
		if !ok || m.Var == nil || m.Var.Name != "e" || len(m.Arms) != len(events) {
			t.Fatalf("expected explicit event cases: %#v", body)
		}
		for i, event := range events {
			if pat, ok := m.Arms[i].Pat.(*ast.PCtor); !ok || pat.Name != event {
				t.Fatalf("event %d: want %s, got %#v", i, event, m.Arms[i].Pat)
			}
		}
	}
	ast.Walk(body, func(n ast.Node) {
		switch n := n.(type) {
		case *ast.TMatch:
			if n.Bare || n.Induction {
				t.Fatal("expected explicit cases")
			}
		case *ast.TAbsurd, *ast.TRefl:
		case ast.Tactic:
			t.Fatalf("unexpected tactic %T", n)
		}
	})
	file, err := parser.Parse(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range file.Decls {
		if proof, ok := decl.(*ast.ProofDecl); ok && proof.Name == "preserve" {
			proof.Body = body
		}
	}
	text := format.File(file)
	if failures := CheckProgram(loadSource(t, string(text))); len(failures) != 0 {
		t.Fatalf("checking emitted proof: %v\n%s", failures, text)
	}
	return body
}

func TestSymbolicSearchPreservation(t *testing.T) {
	for _, tc := range []struct {
		model, region string
		events        []string
	}{
		{"symbolic/reservation/model.gt", "safe(s) && (!s.pending || s.revoked || s.current + 1 == s.request)", []string{"Issue", "Advance", "Revoke", "Deliver"}},
		{"induction/delivery.gt", "safe(s) && (!s.closed || !s.pending || s.invalidated)", []string{"Send", "Fence", "Arrive", "Reopen"}},
	} {
		t.Run(tc.model, func(t *testing.T) {
			model, err := os.ReadFile("../cmd/go4t/testdata/" + tc.model)
			if err != nil {
				t.Fatal(err)
			}
			source := string(model) + fmt.Sprintf(`
func region(s State) Bool { %s }
law preserve(s State, e Event) requires region(s) { region(step(s, e)) } proof { refl }
`, tc.region)
			checkSymbolicSuggestion(t, source, tc.events...)
			weak := strings.Replace(source, tc.region, "safe(s)", 1)
			body, _, failure := SuggestSymbolicProof(context.Background(), loadSource(t, weak), "preserve", "_field")
			if failure == nil || body != nil || IsFuelFailure(failure) {
				t.Fatalf("safety alone should get stuck: %v", failure)
			}
		})
	}
}

func TestSymbolicSearchPremise(t *testing.T) {
	// When ready is false, the goal is closed but the two earlier clauses
	// conflict. Only the premise can suggest the remaining busy split.
	body := checkSymbolicSuggestion(t, `package gate
type State = {busy: Bool, ready: Bool, count: Int}
law preserve(s State) requires s.busy || s.ready requires !s.busy || s.ready {
  s.ready
} proof { refl }
`)
	absurd := false
	ast.Walk(body, func(n ast.Node) {
		if _, ok := n.(*ast.TAbsurd); ok {
			absurd = true
		}
	})
	if !absurd {
		t.Fatal("expected contradiction from requires")
	}
}

func TestSymbolicSearchWideEnumAndRelations(t *testing.T) {
	var source strings.Builder
	source.WriteString("package wide\ntype Phase = Quiet | Queued | Lost\ntype State = {\n")
	for i := range 100 {
		fmt.Fprintf(&source, "  other%d: Bool,\n", i)
	}
	source.WriteString(`  phase: Phase, x: Int, y: Int
}
func accepted(s State) Bool {
  match s.phase { Queued => s.x + 1 == s.y | _ => false }
}
law preserve(s State) { !accepted(s) || (s.y == 1 + s.x) } proof { refl }
`)
	checkSymbolicSuggestion(t, source.String())
	for _, predicate := range []string{
		"!(s.x + 1 >= s.y) || s.y <= 1 + s.x",
		"s.x * s.x - 1 > s.y || s.y >= s.x * s.x - 1",
		"s.x + 1 != s.y || (s.y == 1 + s.x)",
		"!(s.x < -9223372036854775808)",
	} {
		checkSymbolicSuggestion(t, "package order\ntype State = {x: Int, y: Int}\nlaw preserve(s State) { "+predicate+" } proof { refl }\n")
	}
}

func TestSymbolicSearchEventGuard(t *testing.T) {
	checkSymbolicSuggestion(t, `package mail
type Mode = Free | Waiting | Stale deriving Eq
type State = {mode: Mode, key: Int, observed: Int, applied: Bool}
type Event = Apply | Cancel | Refused
func permitted(e Event) Bool { match e { Refused => false | _ => true } }
func next(s State, e Event) State {
  match e {
    Apply if s.mode == Waiting => if s.key == s.observed { s{applied: true} } else { s{applied: false} }
    Refused => s{applied: true}
    _ => s{applied: false}
  }
}
func ok(s State) Bool { !s.applied || s.observed == s.key }
law preserve(s State, e Event) requires permitted(e) { ok(next(s, e)) } proof { refl }
`, "Apply", "Cancel", "Refused")
}

func TestSymbolicSearchRejectsUnsupportedAndCanceled(t *testing.T) {
	p := loadSource(t, `package bad
type Event = Push(Int) | Pop
type State = {n: Int}
type Other = {s: String}
law extra(s Other) { true }
law payload(s State, e Event) { true }
law overflow(s State) { s.n + 1 > s.n }
`)
	for _, name := range []string{"unknown", "extra", "payload", "overflow"} {
		if body, _, failure := SuggestSymbolicProof(context.Background(), p, name, "_field"); body != nil || failure == nil || IsFuelFailure(failure) {
			t.Errorf("%s: got %T, %v", name, body, failure)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if body, _, failure := SuggestSymbolicProof(ctx, p, "overflow", "_field"); body != nil || failure == nil || failure.Cause != context.Canceled {
		t.Fatalf("canceled: got %T, %v", body, failure)
	}
}
