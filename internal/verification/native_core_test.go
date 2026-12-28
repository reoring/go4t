package verification

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/native"
	"github.com/reoring/go4t/internal/synth"
	"github.com/reoring/go4t/verify"
)

func boolCorePair() (native.Stage, native.Candidate) {
	stage := native.Stage{
		Alias: "eligible", Target: "keep", Record: "Flags", Result: "Bool",
		Axes: []string{"ready", "dirty"}, Outcomes: []string{"false", "true"},
		Facts: []native.Expr{{Text: "x"}, {Text: "x"}},
		// Deliberately stale: parity must run the ordinary export of Source.
		Root: &ast.BoolLit{Value: false},
		Source: []byte(`package gate
type Flags = { ready: Bool, dirty: Bool }
func keep(o Flags) Bool { o.ready }
law read(o Flags) { keep(o) == o.ready } proof { refl }
`),
	}
	candidate := native.Candidate{
		Cores: []string{"keepCore"},
		Source: []byte(`package preview
func keepCore(ready, dirty bool) bool { return ready }
func decide(x bool) bool { return keepCore(x, x) }
`),
	}
	return stage, candidate
}

func TestCompareCoreIncludesUnreachableRows(t *testing.T) {
	stage, candidate := boolCorePair()
	r, err := CompareCore(context.Background(), stage, candidate, 0)
	if err != nil || r.Verdict != verify.Exhaustive || r.Checked != 4 {
		t.Fatalf("Bool product: %+v, %v", r, err)
	}
	// The wrapper never supplies (true, false). Changing just that row still
	// has to fail, with the positional arguments in declaration order.
	candidate.Source = []byte(strings.Replace(string(candidate.Source), "return ready", "return ready && dirty", 1))
	r, err = CompareCore(context.Background(), stage, candidate, 0)
	if err != nil || r.Verdict != verify.Counterexample || r.Checked != 3 || !slices.Equal(r.Inputs, []any{true, false}) || r.Want != true || r.Got != false {
		t.Fatalf("wrong unreachable-row witness: %+v, %v", r, err)
	}
}

func TestCompareCoreEnumByConstructor(t *testing.T) {
	// action has an Fn-suffixed mirror; declaration order is not alphabetical.
	table, err := synth.Analyze(`package lifecycle
type Facts = { keep: Bool, branch: Bool }
type Action = Withdraw | Ensure | Idle | Never
synth func action(f Facts) Action
law stop(f Facts) requires !f.keep { action(f) == Withdraw }
law start(f Facts) requires f.keep && !f.branch { action(f) == Ensure }
law done(f Facts) requires f.keep && f.branch { action(f) == Idle }
`)
	if err != nil {
		t.Fatal(err)
	}
	source, err := synth.Emit(table)
	if err != nil {
		t.Fatal(err)
	}
	stage := native.Stage{
		Alias: "action", Target: "action", Record: "Facts", Result: "Action",
		Axes: []string{"keep", "branch"}, Outcomes: []string{"Withdraw", "Ensure", "Idle", "Never"}, Source: source,
	}
	candidate := native.Candidate{
		Cores: []string{"keepCore", "actionCore"},
		Source: []byte(`package preview
import "strings"
func keepCore(ok bool) bool { return ok }
func actionCore(keep bool, branch bool) string {
 if !keep { return "Withdraw" }
 if !branch { return "Ensure" }
 return "Idle"
}
func decide(o observation) string { return actionCore(keepCore(o.ok), strings.TrimSpace(o.branch) != "") }
`),
	}
	r, err := CompareCore(context.Background(), stage, candidate, 1)
	if err != nil || r.Verdict != verify.Exhaustive || r.Checked != 4 {
		t.Fatalf("enum product: %+v, %v", r, err)
	}
	candidate.Source = []byte(strings.Replace(string(candidate.Source), `return "Idle"`, `return "Withdraw"`, 1))
	r, err = CompareCore(context.Background(), stage, candidate, 1)
	if err != nil || r.Verdict != verify.Counterexample || r.Checked != 4 || !slices.Equal(r.Inputs, []any{true, true}) || r.Want != "Idle" || r.Got != "Withdraw" {
		t.Fatalf("wrong last-row constructor witness: %+v, %v", r, err)
	}
	// Even an unreachable constructor belongs to the checked mirror.
	stage.Outcomes = stage.Outcomes[:3]
	if r, err := CompareCore(context.Background(), stage, candidate, 1); err == nil || !strings.Contains(err.Error(), "exported enum") || r.Checked != 0 {
		t.Fatalf("accepted truncated constructor set: %+v, %v", r, err)
	}
}

func TestCompareCoreRejectsInvalidStage(t *testing.T) {
	for _, tc := range []struct {
		name, before, after, diagnostic string
	}{
		{"private function", "keep", "_keep", "no exported go4t function"},
		{"private field", "dirty", "_dirty", "exported bool field"},
		{"non-bool mirror", "dirty: Bool", "dirty: Int", "exported bool field"},
		{"changed field order", "ready: Bool, dirty: Bool", "dirty: Bool, ready: Bool", "declaration order"},
		{"broken law", "== o.ready", "== false", "checking native stage proofs"},
		{"sample", "proof { refl }", "proof { sample(2) }", "not a checked proof"},
		{"import", "package gate", "package gate\nimport \"std/list\"", "standalone source cannot import"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stage, candidate := boolCorePair()
			stage.Source = []byte(strings.ReplaceAll(string(stage.Source), tc.before, tc.after))
			stage.Target = strings.ReplaceAll(stage.Target, tc.before, tc.after)
			stage.Axes[1] = strings.ReplaceAll(stage.Axes[1], tc.before, tc.after)
			r, err := CompareCore(context.Background(), stage, candidate, 0)
			if err == nil || !strings.Contains(err.Error(), tc.diagnostic) || r.Checked != 0 {
				t.Fatalf("expected %q before execution: %+v, %v", tc.diagnostic, r, err)
			}
		})
	}
}

func TestCompareCoreRequiresIsolatedDeclaration(t *testing.T) {
	for _, tc := range []struct {
		name, source, diagnostic string
	}{
		{"method only", `func (x T) keepCore(a,b bool) bool { return a }`, "missing native core"},
		{"duplicate", `func keepCore(a,b bool) bool { return a }; func keepCore(a,b bool) bool { return b }`, "duplicate native core"},
		{"helper", `func keepCore(a,b bool) bool { return helper(a) }; func helper(a bool) bool { return a }`, "isolated native core"},
		{"driver import", `func keepCore(a,b bool) bool { return candidate.Keep(candidate.Flags{Ready:a, Dirty:b}) }`, "isolated native core"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stage, candidate := boolCorePair()
			candidate.Source = []byte("package preview\n" + tc.source)
			if r, err := CompareCore(context.Background(), stage, candidate, 0); err == nil || !strings.Contains(err.Error(), tc.diagnostic) || r.Checked != 0 {
				t.Fatalf("expected %q: %+v, %v", tc.diagnostic, r, err)
			}
		})
	}
}

func TestCompareCoreIncomplete(t *testing.T) {
	stage, candidate := boolCorePair()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r, err := CompareCore(ctx, stage, candidate, 0); !errors.Is(err, context.Canceled) || r.Checked != 0 {
		t.Fatalf("cancellation: %+v, %v", r, err)
	}
	candidate.Source = []byte(`package preview
func keepCore(a,b bool) bool { if a && b { panic("no result") }; return a }
`)
	r, err := CompareCore(context.Background(), stage, candidate, 0)
	if err != nil || r.Verdict != verify.Unknown || r.Checked != 3 || !slices.Equal(r.Inputs, []any{true, true}) {
		t.Fatalf("incomplete traversal: %+v, %v", r, err)
	}
	stage.Axes = make([]string, 64)
	if r, err := CompareCore(context.Background(), stage, candidate, 0); err != nil || r.Verdict != verify.Bounded || r.Checked != 0 {
		t.Fatalf("oversized product: %+v, %v", r, err)
	}
}
