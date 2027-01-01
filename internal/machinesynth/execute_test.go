package machinesynth

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/internal/driver"
)

func TestOracleObservesAllArguments(t *testing.T) {
	// The exported Goal type forces a collision with the goal wrapper.
	const source = `package gate
type State = Cold | Warm deriving Eq
type Event = Sync | Flip deriving Eq
type Goal = Reached
alias Snapshot = State
alias Flag = Bool
func describe(g Goal) String { "//go4t:allowed legal" }
func initial() Snapshot { Warm }
func _hot(s Snapshot) Flag { s == Warm }
func goal(s State) Bool { _hot(s) }
func safe(prior Bool, s State, e Event, next State) Bool {
  prior && s == Cold && e == Flip && next == Warm
}
func receipt(prior Bool, s State, e Event, next State) Bool {
  !prior && s == Warm && e == Sync && next == Cold
}
func retain(s State, next Snapshot) Flag { s == next }
`
	o, err := loadOracle(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	safe, receipt := make([]bool, 16), make([]bool, 16)
	safe[11], receipt[4] = true, true
	if !slices.Equal(o.States, []string{"Cold", "Warm"}) || !slices.Equal(o.Events, []string{"Sync", "Flip"}) || o.Initial != 1 ||
		!slices.Equal(o.Goal, []bool{false, true}) || !slices.Equal(o.Retain, []bool{true, false, false, true}) ||
		!slices.Equal(o.Safe, safe) || !slices.Equal(o.Receipt, receipt) {
		t.Fatalf("wrong argument order or partial oracle: %+v", o)
	}
}

func TestMachineRejectsInvalidMirrors(t *testing.T) {
	m := machineModel{domains: domains{States: []string{"Cold", "Warm"}, Events: []string{"Sync"}}, emitted: true}
	for _, tc := range []struct {
		name   string
		change func(codegen.ExportTable)
	}{
		{"wrong source key", func(x codegen.ExportTable) { delete(x.Functions, "step"); x.Functions["Step"] = "Step" }},
		{"private wrapper", func(x codegen.ExportTable) { x.Functions["initial"] = "initial" }},
		{"missing State", func(x codegen.ExportTable) { x.Variants["State"] = x.Variants["State"][:1] }},
		{"wrong source", func(x codegen.ExportTable) { x.Variants["Event"][0].Source = "Other" }},
		{"not a constant", func(x codegen.ExportTable) { x.Variants["Event"][0].Enum = false }},
		{"bad identifier", func(x codegen.ExportTable) { x.Variants["Event"][0].Name = "Event.Sync" }},
		{"repeated constant", func(x codegen.ExportTable) { x.Variants["State"][1].Name = "First" }},
	} {
		x := codegen.ExportTable{
			Functions: map[string]string{"initial": "Initial", "step": "Step"},
			Variants: map[string][]codegen.ExportVariant{
				"State": {{Name: "First", Source: "Cold", Enum: true}, {Name: "Second", Source: "Warm", Enum: true}},
				"Event": {{Name: "Only", Source: "Sync", Enum: true}},
			},
		}
		tc.change(x)
		if _, err := m.driver(x); err == nil {
			t.Errorf("accepted %s", tc.name)
		}
	}
}

func TestMachineChecksActualConstantOrdinals(t *testing.T) {
	ctx := context.Background()
	d := domains{States: []string{"Cold", "Warm"}, Events: []string{"Sync"}}
	m, err := checkMachine(ctx, bindingImplementation, &d)
	if err != nil {
		t.Fatal(err)
	}
	module, err := driver.New()
	if err != nil {
		t.Fatal(err)
	}
	defer module.Close()
	pkg, err := codegen.GeneratePackage(m.program, "candidate", module.Dir, codegen.Options{})
	if err != nil {
		t.Fatal(err)
	}
	// Source names are still in declaration order, but the two named Go
	// constants now resolve to the opposite ordinals in the actual package.
	v := pkg.Exports.Variants["State"]
	v[0].Name, v[1].Name = v[1].Name, v[0].Name
	source, err := m.driver(pkg.Exports)
	if err != nil {
		t.Fatal(err)
	}
	if err := module.WritePackage("candidate", pkg.Sources); err != nil {
		t.Fatal(err)
	}
	if err := module.Build(ctx, source); err != nil {
		t.Fatal(err)
	}
	var got observation
	if err := module.RunJSON(ctx, 5*time.Second, nil, &got); err == nil || !strings.Contains(err.Error(), "run verification driver") {
		t.Fatalf("expected execution to reject swapped ordinals, got %+v, %v", got, err)
	}
}

func TestMachineRejectsMalformedObservations(t *testing.T) {
	m := machineModel{domains: domains{States: []string{"Cold"}, Events: []string{"Sync"}}, emitted: true}
	for _, data := range []string{
		`{"Next":[0]}`, `{"Initial":1,"Next":[0]}`, `{"Initial":0,"Next":[]}`,
		`{"Initial":0,"Next":[null]}`, `{"Initial":0,"Next":[-1]}`, `{"Initial":0,"Next":[1]}`,
	} {
		var r observation
		if err := json.Unmarshal([]byte(data), &r); err == nil && m.validate(r) == nil {
			t.Errorf("accepted invalid implementation: %s", data)
		}
	}
	m.emitted = false
	for _, data := range []string{
		`{"Initial":0,"Goal":[true],"Retain":[true],"Safe":[true],"Receipt":[false,true]}`,
		`{"Initial":0,"Goal":[true],"Retain":[true],"Safe":[true,true],"Receipt":[false,null]}`,
	} {
		var r observation
		if err := json.Unmarshal([]byte(data), &r); err == nil && m.validate(r) == nil {
			t.Errorf("accepted invalid oracle: %s", data)
		}
	}
}
