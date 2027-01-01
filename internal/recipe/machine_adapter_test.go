package recipe

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/codegen"
)

func TestMachineAdapterRejectsInvalidMirrors(t *testing.T) {
	const machine = `package core
	type State = Cold | Warm
	type Event = Sync | Flip
	func initial() State { Cold }
	func step(s State, e Event) State { match e { Sync => s | Flip => Warm } }
	type Intent = Maintain | Pause
	func intent(input Bool) Intent { if input { Maintain } else { Pause } }
	`
	pkg, err := specialize(machine+fmt.Sprintf(policy, "Pause", "Maintain"), "operator")
	if err != nil {
		t.Fatal(err)
	}
	b := machineBinding{
		Kind: "Notice", Plural: "notices", Events: map[string]string{"Sync": "Y", "Flip": "X"},
		ConfigMap: &machineConfigMap{When: "Warm", Key: "note"},
	}
	if _, err := b.adapter(pkg.Exports); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, problem string
		change        func(codegen.ExportTable)
	}{
		{"private initial", "initial", func(x codegen.ExportTable) { x.Functions["initial"] = "initial" }},
		{"wrong source key", "step", func(x codegen.ExportTable) { delete(x.Functions, "step"); x.Functions["Step"] = "Step" }},
		{"missing decision", "decide", func(x codegen.ExportTable) { delete(x.Functions, "decide") }},
		{"missing enabling state", "Warm", func(x codegen.ExportTable) { x.Variants["State"] = x.Variants["State"][:1] }},
		{"partial alphabet", "Event", func(x codegen.ExportTable) { x.Variants["Event"] = x.Variants["Event"][:1] }},
		{"unbound event", "Other", func(x codegen.ExportTable) { x.Variants["Event"][0].Source = "Other" }},
		{"duplicate source", "Event", func(x codegen.ExportTable) { x.Variants["Event"][1].Source = "Sync" }},
		{"duplicate constant", "Event", func(x codegen.ExportTable) { x.Variants["Event"][1].Name = x.Variants["Event"][0].Name }},
		{"invalid identifier", "Event", func(x codegen.ExportTable) { x.Variants["Event"][0].Name = "Event.Sync" }},
		{"not a constant", "State", func(x codegen.ExportTable) { x.Variants["State"][0].Enum = false }},
		{"partial child conversion", "Child", func(x codegen.ExportTable) { x.Variants["Child"] = x.Variants["Child"][1:] }},
		{"unknown action", "Action", func(x codegen.ExportTable) { x.Variants["Action"][0].Source = "Other" }},
	} {
		x := codegen.ExportTable{
			Functions: maps.Clone(pkg.Exports.Functions),
			Variants:  make(map[string][]codegen.ExportVariant),
		}
		for name, variants := range pkg.Exports.Variants {
			x.Variants[name] = slices.Clone(variants)
		}
		tc.change(x)
		if out, err := b.adapter(x); out != nil || err == nil || !strings.Contains(err.Error(), tc.problem) {
			t.Errorf("%s: expected %q and no adapter, got %v", tc.name, tc.problem, err)
		}
	}
}
