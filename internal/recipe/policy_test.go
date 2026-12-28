package recipe

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

const messageBinding = `package messages
//go4t:owned-config-map example.org/api/v1.Message Spec.Suspended Spec.Message message
`

func TestRejectInvalidControllerInput(t *testing.T) {
	for _, tc := range []struct{ source, problem string }{
		{"package messages", "missing"},
		{messageBinding + "//go4t:owned-config-map example.org/api/v1.Other Spec.A Spec.B key", "only one"},
		{strings.Replace(messageBinding, "Spec.Suspended", "Spec.Flag()", 1), "exported"},
		{strings.Replace(messageBinding, " message\n", " ..data\n", 1), "key"},
		{messageBinding + "func decide(x Bool) Bool { x }", "intent laws"},
		{messageBinding + "law enabled() { intent(false) == Maintain }", "UNDERSPECIFIED"},
		{messageBinding + "law enabled() { intent(false) == Maintain }\nlaw stop() { intent(false) == Pause }", "CONFLICT"},
	} {
		got, err := Generate(tc.source)
		if err == nil || !strings.Contains(err.Error(), tc.problem) || got != nil {
			t.Fatalf("%s: expected %q with no output, got %v", tc.source, tc.problem, err)
		}
	}
}

func TestMissingIntentPointsToBoundField(t *testing.T) {
	_, err := Generate(messageBinding + "law enabled() { intent(false) == Maintain }")
	if err == nil || !strings.Contains(err.Error(), "2:1: Message.Spec.Suspended") || !strings.Contains(err.Error(), "input = true") {
		t.Fatalf("missing binding or uncovered input: %v", err)
	}
}

func TestProjectionMustBeTotal(t *testing.T) {
	const src = `package v1
	type Message struct { Spec Spec; Optional *Spec }
	type Spec struct { Suspended bool; Message string }
	`
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, "message.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	contract, err := parseControllerInput(messageBinding)
	if err != nil {
		t.Fatal(err)
	}
	b, err := parseBinding(contract)
	if err != nil {
		t.Fatal(err)
	}
	config := types.Config{}
	api, err := config.Check(b.path, set, []*ast.File{file}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.checkProjection(api); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"Spec.Missing", "Spec.Suspended", "Optional.Message"} {
		b.value = field
		if err := b.checkProjection(api); err == nil || !strings.Contains(err.Error(), field) {
			t.Fatalf("accepted unsafe binding or lost field name %s: %v", field, err)
		}
	}
}

func TestRecipeRejectsUnsafeSpecialization(t *testing.T) {
	const target = `package messages
	type Intent = Maintain | Pause
	func intent(input Bool) Intent { if input { Pause } else { Maintain } }
	`
	program := target + fmt.Sprintf(policy, "Maintain", "Pause")
	if _, err := specialize(program, "messages"); err != nil {
		t.Fatal(err)
	}
	for _, mutation := range []struct{ from, to, law string }{
		{"Foreign => Blocked", "Foreign => PatchKey", "recipeForeign"},
		{"_step(intent(input), child)", "_step(intent(!input), child)", "recipeFalse"},
	} {
		bad := strings.Replace(program, mutation.from, mutation.to, 1)
		if _, err := specialize(bad, "messages"); err == nil || !strings.Contains(err.Error(), mutation.law) {
			t.Fatalf("expected failed proof of %s: %v", mutation.law, err)
		}
	}
}
