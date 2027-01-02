package machinesynth

import (
	"context"
	"strings"
	"testing"
)

const bindingRequirements = `package gate
type State = Cold | Warm
type Event = Sync | Flip
func initial() State { Cold }
func goal(s State) Bool { true }
func safe(prior Bool, s State, e Event, next State) Bool { true }
func receipt(prior Bool, s State, e Event, next State) Bool { prior }
func retain(s State, next State) Bool { true }
`

func TestMachineRejectsInvalidRolesAndDependencies(t *testing.T) {
	for _, tc := range []struct{ old, replacement, want string }{
		{"initial()", "initial(s State)", "initial() State"},
		{"goal(s State) Bool { true }", "goal(s State) State { s }", "goal(State) Bool"},
		{"safe(prior Bool, s State, e Event", "safe(prior Bool, s Event, e State", "safe(Bool, State, Event, State) Bool"},
		{"receipt(prior Bool, s State, e Event, next State)", "receipt(prior Bool, s State, e Event)", "receipt(Bool, State, Event, State) Bool"},
		{"func retain(s State", "type Other = Start | End\nfunc retain(s Other", "retain(State, State) Bool"},
		{"func goal(s State) Bool { true }", "let goal = true", "monomorphic function \"goal\""},
		{"goal(s State)", "goal[T](s T)", "monomorphic function \"goal\""},
		{"func receipt", "func _receipt", "function \"receipt\""},
		{"Cold | Warm", "Cold | Warm(Bool)", "nullary State"},
		{"Sync | Flip", "Sync | Flip{value: Bool}", "nullary Event"},
		{"type State = Cold | Warm", "type Local = Cold | Warm\nalias State = Local", "State enum"},
		{"{ Cold }", "{ initial() }", "recursive"},
		{"{ prior }", "{ loop(prior) }\nfunc loop(b Bool) Bool { loop(b) }", "recursive"},
		{"{ prior }", "{ identity(prior) }\nfunc identity[T](x T) T { x }", "generic"},
	} {
		source := strings.Replace(bindingRequirements, tc.old, tc.replacement, 1)
		if _, err := checkMachine(context.Background(), source, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: want %q, got %v", tc.replacement, tc.want, err)
		}
	}
}

func TestMachineRejectsIgnoredInputs(t *testing.T) {
	for _, tc := range []struct{ extra, want string }{
		{`import "local"`, "import"},
		{`extern func clock() Bool = "example.invalid".Clock`, "extern"},
		{"// go4t:allowed legal", "directive"},
		{"func extra() Bool { true } //go4t:reach More", "directive"},
		{"func step(s State, e Event) State { s }", "must not supply step"},
		{"let step = true", "must not supply step"},
		{"law additional() { true } proof { refl }", "unexpected law"},
	} {
		source := strings.Replace(bindingRequirements, "package gate\n", "package gate\n"+tc.extra+"\n", 1)
		if _, err := checkMachine(context.Background(), source, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: want %q, got %v", tc.extra, tc.want, err)
		}
	}
}

func TestMachineRejectsInvalidTransitionsBeforeBuild(t *testing.T) {
	t.Setenv("PATH", "")
	const row = "//go4t:transition Cold Sync Cold\n"
	for _, tc := range []struct{ extra, want string }{
		{"//go4t:transition", "expected //go4t:transition STATE EVENT NEXT"},
		{"//go4t:transition Cold Sync", "expected //go4t:transition STATE EVENT NEXT"},
		{"//go4t:transition Cold Sync Warm extra", "expected //go4t:transition STATE EVENT NEXT"},
		{"func extra() Bool { true } //go4t:transition Cold Sync Warm", "standalone"},
		{"//go4t:transition Hot Sync Cold", `unknown State "Hot"`},
		{"//go4t:transition Sync Sync Cold", `unknown State "Sync"`},
		{"//go4t:transition Cold Warm Cold", `unknown Event "Warm"`},
		{"//go4t:transition Cold Sync Flip", `unknown next State "Flip"`},
		{row + row, "duplicate //go4t:transition"},
		{row + "//go4t:transition Cold Sync Warm", "conflicting //go4t:transition"},
		{row + "//go4t:allowed legal", "unsupported machine directive"},
		{row + "func step(s State, e Event) State { s }", "must not supply step"},
	} {
		o, err := loadOracle(context.Background(), bindingRequirements+tc.extra)
		if o != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: want %q before execution, got %+v, %v", tc.extra, tc.want, o, err)
		}
	}
}

func TestOracleBoundsBeforeBuild(t *testing.T) {
	// Two states and ten events would require 2^20 complete tables.
	source := strings.Replace(bindingRequirements, "Sync | Flip", "A | B | C | D | E | F | G | H | I | J", 1)
	t.Setenv("PATH", "")
	// Fixing one row would halve the candidate space, but not the budget.
	for _, extra := range []string{"", "//go4t:transition Cold A Cold"} {
		if o, err := loadOracle(context.Background(), source+extra); o != nil || err == nil || !strings.Contains(err.Error(), "BOUNDED") {
			t.Fatalf("expected the table bound without invoking Go, got %+v, %v", o, err)
		}
	}
}

const bindingImplementation = `package core
type State = Cold | Warm deriving Eq
type Event = Sync deriving Eq
func initial() State { Cold }
func step(s State, e Event) State { s }
law row0() { step(Cold, Sync) == Cold } proof { refl }
law row1() { step(Warm, Sync) == Warm } proof { refl }
`

func TestImplementationRequiresCompleteCheckedRows(t *testing.T) {
	d := domains{States: []string{"Cold", "Warm"}, Events: []string{"Sync"}}
	for _, tc := range []struct{ old, replacement, want string }{
		{"package core", "package core\n//go4t:transition Cold Sync Cold", "unsupported machine directive"},
		{"Cold | Warm", "Warm | Cold", "domain"},
		{"Sync deriving", "Sync | Flip deriving", "domain"},
		{"law row1() { step(Warm, Sync) == Warm } proof { refl }", "", "missing step equation"},
		{"step(Warm, Sync) == Warm", "step(Cold, Sync) == Cold", "duplicate step equation"},
		{"step(Cold, Sync) == Cold", "step(Cold, Sync) == step(Cold, Sync)", "concrete step equation"},
		{"step(Cold, Sync) == Cold", "step(Cold, Sync) == Warm", "law row0"},
		{"proof { refl }", "proof { sample(1) }", "explicit proof"},
		{"proof { refl }", "", "explicit proof"},
	} {
		source := strings.Replace(bindingImplementation, tc.old, tc.replacement, 1)
		if _, err := runImplementation(context.Background(), d, []byte(source)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: want %q, got %v", tc.replacement, tc.want, err)
		}
	}
}
