package verification

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/verify"
	a "github.com/reoring/go4t/verify/abstraction"
	c "github.com/reoring/go4t/verify/conformance"
	"github.com/reoring/go4t/verify/temporal"
)

func TestEmitAbstractionCompiledBoundary(t *testing.T) {
	ctx := context.Background()
	// Class0 and Observation collide with generated constructors, enabled
	// with a role, and event with a Go type. Two fields share one enum.
	m := a.Model[bool]{
		Events:  []string{"Class0", "Observation", "Reset"},
		Allowed: func(s bool, i int) bool { return s || i != 2 },
		Step:    func(s bool, i int) bool { return i == 0 || i == 1 && s },
		Label: func(s bool) a.StateLabel {
			phase := "Pending"
			if s {
				phase = "Done"
			}
			return a.StateLabel{
				Safety: []bool{!s, s, true}, Trigger: !s, Goal: s,
				Observation: c.Fields{"ready": strconv.FormatBool(s), "phase": phase, "previous": "Pending"},
			}
		},
		Output: func(s bool, i int, next bool) a.TransitionOutput {
			var cost uint64
			out := a.TransitionOutput{Taken: i == 1 || s != next, Cost: &cost}
			if !s && i == 0 {
				read := c.Mark{Kind: c.Read, Name: "Read"}
				out.Marks = []c.Mark{read, {Kind: c.Effect, Name: "Patch"}, read}
				cost = 3
			}
			return out
		},
	}
	phase := []string{"Pending", "Done", "Unused"}
	p := a.Plan{
		Name: "Full", Invariants: []string{"safe", "event", "enabled"},
		Conformance: "Boundary", Progress: "Delivery",
		Fields:  []a.Field{{Name: "ready"}, {Name: "phase", Values: phase}, {Name: "previous", Values: phase}},
		Effects: []string{"Read", "Patch", "Other"}, Reads: []string{"Read"}, Cost: true,
		Fairness:   temporal.Fairness{Weak: []string{"Observation"}, Strong: []string{"Reset"}},
		Candidates: []string{"Class0", "Reset"},
	}
	built := a.Build(ctx, m, p, a.Limits{Depth: -1})
	if built.Verdict != verify.Exhaustive {
		t.Fatalf("fixture: %+v", built)
	}
	model := built.Checked.Artifact()
	source, err := EmitAbstraction(ctx, model)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := renderAbstraction(ctx, built.Checked.Artifact()); err != nil || !bytes.Equal(source, again) {
		t.Fatalf("nondeterministic source: %v", err)
	}

	// Both mutants are well-typed. Reordering a repeated checkpoint and
	// enabling a silent loop must fail at the compiled comparison, not parsing.
	bad := bytes.Replace(source, []byte("[Read, Patch, Read]"), []byte("[Read, Read, Patch]"), 1)
	if err := checkEmittedAbstraction(ctx, model, bad); err == nil || !strings.Contains(err.Error(), "output mismatch at class 0, event 0") {
		t.Fatalf("checkpoint order: %v", err)
	}
	mutant := built.Checked.Artifact()
	row := &mutant.Quotient.Rows[0]
	row.Edges = append(row.Edges, a.Edge{Event: 2, To: 0, TransitionOutput: a.TransitionOutput{Cost: new(uint64)}})
	bad, err = renderAbstraction(ctx, mutant)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkEmittedAbstraction(ctx, model, bad); err == nil || !strings.Contains(err.Error(), "allowedness mismatch at class 0, event 2") {
		t.Fatalf("refusal changed to stutter: %v", err)
	}
}

func TestEmitAbstractionInvariantOnly(t *testing.T) {
	ctx := context.Background()
	m := a.Model[bool]{
		Events:  []string{"Wait", "Disabled"},
		Allowed: func(_ bool, i int) bool { return i == 0 },
		Step:    func(_ bool, _ int) bool { return false },
		Label:   func(_ bool) a.StateLabel { return a.StateLabel{Safety: []bool{false}} },
	}
	result := a.Build(ctx, m, a.Plan{Invariants: []string{"safe"}}, a.Limits{Depth: -1})
	if result.Verdict != verify.Exhaustive {
		t.Fatalf("fixture: %+v", result)
	}
	source, err := EmitAbstraction(ctx, *result.Artifact)
	if err != nil {
		t.Fatal(err)
	}
	file, err := parser.Parse(string(source))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range file.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			switch d.Name {
			case "initial", "step", "safe", "allowed":
			default:
				if !strings.HasPrefix(d.Name, "_") {
					t.Errorf("unexpected public role: %s", d.Name)
				}
			}
		case *ast.TypeDecl:
			if d.Name != "State" && d.Name != "Event" {
				t.Errorf("unexpected type: %s", d.Name)
			}
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if data, err := EmitAbstraction(canceled, *result.Artifact); data != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled emission returned %d bytes, %v", len(data), err)
	}
}
