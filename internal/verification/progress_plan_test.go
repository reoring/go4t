package verification

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

const progressResolverModel = `package gate
type State = Pending | Done
type Event = Some | Wait | None | Ack
alias Snapshot = State
alias Signal = Event
alias Flag = Bool
func initial() Snapshot { Pending }
func step(s State, e Signal) Snapshot { s }
func head(s Snapshot) Flag { true }
func goal(s State) Bool { false }
func legal(s State, e Event) Bool { true }
func active(s State, e Event) Bool { true }
func credit(s Snapshot, e Signal, next Snapshot) Flag { true }
func note() String { "//go4t:strong Unknown" }
`

const progressResolverPlan = `package gate
//go4t:progress Retry
//go4t:when head
//go4t:eventually goal
`

const progressResolverEdges = `//go4t:allowed legal
//go4t:enabled active
//go4t:taken credit
`

func progressResolverRequest(t *testing.T, dir, model, plan string) ProgressRequest {
	t.Helper()
	var files []*ast.File
	for i, src := range []string{model, plan} {
		file, err := parser.Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		file.Name = []string{"model.gt", "plan.gt"}[i]
		files = append(files, file)
	}
	mods, err := modules.LoadFiles(files, dir)
	if err != nil {
		t.Fatal(err)
	}
	prog, err := types.Check(mods)
	if err != nil {
		t.Fatal(err)
	}
	return ProgressRequest{Modules: mods, Program: prog, Name: "Retry"}
}

func TestResolveProgressActions(t *testing.T) {
	dir := t.TempDir()
	resolve := func(extra string) progressPlan {
		t.Helper()
		plan, err := resolveProgress(progressResolverRequest(t, dir, progressResolverModel, progressResolverPlan+extra))
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	all := resolve("")
	if !slices.Equal(all.Events, []string{"Some", "Wait", "None", "Ack"}) || !slices.Equal(all.Candidates, all.Events) ||
		all.Declared.Weak != nil || all.Declared.Strong != nil || all.Allowed != "" || all.Enabled != "" || all.Taken != "" {
		t.Fatalf("wrong source alphabet or defaults: %+v", all)
	}
	const declarations = progressResolverEdges + "//go4t:strong None\n//go4t:weak Ack Some\n"
	declared := resolve(declarations)
	if declared.Trigger != "head" || declared.Goal != "goal" || declared.Allowed != "legal" || declared.Enabled != "active" || declared.Taken != "credit" ||
		!slices.Equal(declared.Declared.Weak, []string{"Some", "Ack"}) || !slices.Equal(declared.Declared.Strong, []string{"None"}) ||
		!slices.Equal(declared.Candidates, []string{"Some", "None", "Ack"}) {
		t.Fatalf("lost selectors or declaration order: %+v", declared)
	}
	explicit := resolve(declarations + "//go4t:candidates Wait Some\n")
	if !slices.Equal(explicit.Candidates, []string{"Some", "Wait"}) || !slices.Equal(explicit.Declared.Strong, declared.Declared.Strong) {
		t.Fatalf("explicit candidates must be independent of declarations: %+v", explicit)
	}
}

func TestResolveProgressTrackedUnion(t *testing.T) {
	dir := t.TempDir()
	events := make([]string, 65)
	for i := range events {
		events[i] = fmt.Sprintf("E%d", i)
	}
	model := strings.Replace(progressResolverModel, "Some | Wait | None | Ack", strings.Join(events, " | "), 1)
	declared := progressResolverPlan + "//go4t:weak " + strings.Join(events[:64], " ") + "\n"
	plan, err := resolveProgress(progressResolverRequest(t, dir, model, declared+"//go4t:candidates E63\n"))
	if err != nil || !slices.Equal(plan.Events, events) || !slices.Equal(plan.Declared.Weak, events[:64]) {
		t.Fatalf("64 tracked actions in a larger alphabet: %+v, %v", plan, err)
	}
	for _, src := range []string{progressResolverPlan, declared + "//go4t:candidates E64\n"} {
		if _, err := resolveProgress(progressResolverRequest(t, dir, model, src)); err == nil || !strings.Contains(err.Error(), "64") {
			t.Errorf("accepted 65 distinct tracked actions: %v", err)
		}
	}
}

func TestResolveProgressRejectsDirectives(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct{ old, replacement, want string }{
		{"gate\n//go4t:", "gate //go4t:", "standalone"},
		{"progress Retry", "progress Later", "Retry"},
		{"progress Retry", "progress _", "invalid"},
		{"progress Retry", "progress Retry!", "invalid"},
		{"progress Retry", "progress Retry\n//go4t:progress Retry", "duplicate"},
		{"//go4t:progress Retry", "", "before"},
		{"//go4t:when head", "", "missing //go4t:when"},
		{"//go4t:eventually goal", "", "missing //go4t:eventually"},
		{"when head", "when head goal", "invalid"},
		{"when head", "when head\n//go4t:when goal", "duplicate"},
		{"eventually goal", "eventualy goal", "unknown"},
		{"eventually goal", "eventually goal\n//go4t:enable active", "unknown"},
		{"eventually goal", "eventually goal\n//go4t:weak", "invalid"},
		{"eventually goal", "eventually goal\n//go4t:weak Some\n//go4t:weak Ack", "duplicate"},
		{"eventually goal", "eventually goal\n//go4t:weak Ack\n//go4t:strong Ack", "both"},
		{"eventually goal", "eventually goal\n//go4t:strong @terminal", "unknown event"},
		{"eventually goal", "eventually goal\n//go4t:candidates EventAck", "unknown event"},
		{"eventually goal", "eventually goal\n//go4t:candidates Some Some", "duplicate event"},
	} {
		src := strings.Replace(progressResolverPlan, tc.old, tc.replacement, 1)
		_, err := resolveProgress(progressResolverRequest(t, dir, progressResolverModel, src))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: expected %q, got %v", tc.replacement, tc.want, err)
		}
	}
	model := progressResolverModel + "//go4t:progress Retry\n"
	plan := strings.Replace(progressResolverPlan, "//go4t:progress Retry", "", 1)
	if _, err := resolveProgress(progressResolverRequest(t, dir, model, plan)); err == nil || !strings.Contains(err.Error(), "model.gt") {
		t.Fatalf("split directives: %v", err)
	}
}

func TestResolveProgressImportedIdentity(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "policy"), 0755); err != nil {
		t.Fatal(err)
	}
	const policy = `package policy
//go4t:progress Other
type State = Waiting | Ready
func ok(s State) Bool { true }
`
	if err := os.WriteFile(filepath.Join(dir, "policy", "policy.gt"), []byte(policy), 0644); err != nil {
		t.Fatal(err)
	}
	const model = `package gate
import "policy"
type Flags = {ready: Bool, phase: policy.State}
type State = View{left: Flags, right: Flags}
type Event = Tick
func initial() State { View(Flags(true, policy.Waiting), Flags(false, policy.Ready)) }
func step(s State, e Event) State { s }
func head(s State) Bool { policy.ok(s.left.phase) }
func goal(s State) Bool { s.right.ready }
func wrong(s policy.State) Bool { true }
func _private(s State) Bool { true }
let constant = true
`
	if _, err := resolveProgress(progressResolverRequest(t, dir, model, progressResolverPlan)); err != nil {
		t.Fatal(err)
	}
	for _, selector := range []string{"ok", "policy.ok", "wrong", "Head", "tail", "_private", "constant"} {
		plan := strings.Replace(progressResolverPlan, "when head", "when "+selector, 1)
		if _, err := resolveProgress(progressResolverRequest(t, dir, model, plan)); err == nil || !strings.Contains(err.Error(), selector) {
			t.Errorf("accepted non-entry name or wrong State identity %q: %v", selector, err)
		}
	}
}

func TestResolveProgressRejectsIneligibleData(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct{ data, initial string }{
		{"{value: Int}", "State(0)"},
		{"{value: Float}", "State(0.0)"},
		{"{value: String}", `State("")`},
		{"{value: List[Bool]}", "State([true])"},
		{"{value: func(Bool) Bool}", "State(func(x Bool) => x)"},
		{"Box(Bool)", "Box(false)"},
		{"Pending | Done(Bool)", "Pending"},
	} {
		model := strings.NewReplacer("Pending | Done", tc.data, "{ Pending }", "{ "+tc.initial+" }").Replace(progressResolverModel)
		if _, err := resolveProgress(progressResolverRequest(t, dir, model, progressResolverPlan)); err == nil || !strings.Contains(err.Error(), "State") {
			t.Errorf("accepted State = %s: %v", tc.data, err)
		}
	}
	model := strings.Replace(progressResolverModel, "None | Ack", "None | Ack(Bool)", 1)
	if _, err := resolveProgress(progressResolverRequest(t, dir, model, progressResolverPlan)); err == nil || !strings.Contains(err.Error(), "nullary Event constructor Ack") {
		t.Fatalf("payload event: %v", err)
	}
}

// Check the qualified field types independently of the external or recursive
// calls that would be needed to construct these values in initial().
func TestProgressDataRejectsOpaqueAndCyclicFields(t *testing.T) {
	model := strings.Replace(progressResolverModel, "package gate", `package gate
import "std/timepoint"
type Clock = {instant: timepoint.Instant}
type Index = {entries: Map[Bool, Bool]}
type Chain = {next: Chain}`, 1)
	req := progressResolverRequest(t, t.TempDir(), model, progressResolverPlan)
	for _, name := range []string{"Clock", "Index", "Chain"} {
		data := req.Program.DataTypes[name]
		if data == nil || finiteProgressData(req.Program, data, make(map[*types.DataType]bool)) {
			t.Errorf("%s must not be used as a finite state key", name)
		}
	}
}

func TestResolveProgressSignaturesAndRoots(t *testing.T) {
	dir := t.TempDir()
	const model = progressResolverModel + `func loop(s State) Bool { loop(s) }
func identity[T](v T) T { v }
extern func clock(s State) Bool = "example.invalid".Clock
`
	const plan = progressResolverPlan + progressResolverEdges
	if _, err := resolveProgress(progressResolverRequest(t, dir, model, plan)); err != nil {
		t.Fatalf("an unselected helper is not a model dependency: %v", err)
	}
	for _, tc := range []struct{ old, replacement, want string }{
		{"initial()", "initial(s State)", "initial() State"},
		{"step(s State, e Signal)", "step(s State, e State)", "step(State, Event) State"},
		{"head(s Snapshot)", "head(s Snapshot, e Signal)", "head(State) Bool"},
		{"goal(s State) Bool { false }", "goal(s State) State { s }", "goal(State) Bool"},
		{"legal(s State, e Event)", "legal(e Event, s State)", "legal(State, Event) Bool"},
		{"active(s State, e Event)", "active(s State)", "active(State, Event) Bool"},
		{"next Snapshot", "next Signal", "credit(State, Event, State) Bool"},
		{"head(s Snapshot)", "head[T](s T)", "monomorphic"},
		{"initial() Snapshot { Pending }", "initial() Snapshot { initial() }", "recursive"},
		{"Snapshot { s }", "Snapshot { step(s, e) }", "recursive"},
		{"head(s Snapshot) Flag { true }", "head(s Snapshot) Flag { loop(s) }", "recursive"},
		{"goal(s State) Bool { false }", "goal(s State) Bool { identity(false) }", "generic"},
		{"legal(s State, e Event) Bool { true }", "legal(s State, e Event) Bool { loop(s) }", "recursive"},
		{"active(s State, e Event) Bool { true }", "active(s State, e Event) Bool { clock(s) }", "extern"},
		{"next Snapshot) Flag { true }", "next Snapshot) Flag { loop(next) }", "recursive"},
	} {
		src := strings.Replace(model, tc.old, tc.replacement, 1)
		_, err := resolveProgress(progressResolverRequest(t, dir, src, plan))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: expected %q, got %v", tc.replacement, tc.want, err)
		}
	}
}
