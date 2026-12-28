package codegen

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestMirrorExportTable(t *testing.T) {
	program := mirrorProgram(t, map[string]string{"main.gt": `package policy
type World = World { revision: Int, active: Bool, ownerID: String }
type Event = Wake | Lose
type Change[A] = Write(A, Int) | Skip
func world(w World) Bool { w.active }
func eventWake(e Event) Bool { match e { Wake => true | Lose => false } }
func changeWorldWrite(c Change[World]) Int {
  match c { Write(w, n) => w.revision + n | Skip => 0 }
}
func decideFn(w World) String { w.ownerID }
func _hidden(w World) Bool { w.active }
func identity[A](x A) A { x }
`})
	pkg, err := GeneratePackage(program, "core", "", Options{})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := GenerateInDir(program, "core", "", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(pkg.Sources, plain) {
		t.Fatal("collecting mirror exports changed generated Go sources")
	}
	want := ExportTable{
		Functions: map[string]string{
			"world": "WorldFn", "eventWake": "EventWakeFn",
			"changeWorldWrite": "ChangeWorldWriteFn", "decideFn": "DecideFn",
		},
		Records: map[string][]ExportField{
			"World":            {{Name: "Revision", Type: "int64"}, {Name: "Active", Type: "bool"}, {Name: "OwnerID", Type: "string"}},
			"ChangeWorldWrite": {{Name: "F0", Type: "World"}, {Name: "F1", Type: "int64"}},
			"ChangeWorldSkip":  {},
		},
		Variants: map[string][]ExportVariant{
			"Event": {
				{Name: "EventWake", Source: "Wake", Enum: true},
				{Name: "EventLose", Source: "Lose", Enum: true},
			},
			"ChangeWorld": {
				{Name: "ChangeWorldWrite", Source: "Write"},
				{Name: "ChangeWorldSkip", Source: "Skip"},
			},
		},
	}
	if !reflect.DeepEqual(pkg.Exports, want) {
		t.Fatalf("export table = %#v, want %#v", pkg.Exports, want)
	}
	for name, want := range map[string]string{"world": "WorldFn", "WorldFn": "WorldFn", "eventWakeFn": "EventWakeFn", "DecideFn": "DecideFn"} {
		if got, err := pkg.Exports.Function(name); err != nil || got != want {
			t.Errorf("Function(%q) = %q, %v, want %q", name, got, err, want)
		}
	}
	// The unrelated decideFn must not make a missing decide resolvable.
	for _, name := range []string{"decide", "_hidden", "identity"} {
		if got, err := pkg.Exports.Function(name); err == nil || got != "" {
			t.Errorf("Function(%q) = %q, %v, want a missing export", name, got, err)
		}
	}

	functions := pkg.Exports.Functions
	events := pkg.Exports.Variants["Event"]
	changes := pkg.Exports.Variants["ChangeWorld"]
	runMirrorConsumer(t, pkg.Sources, fmt.Sprintf(`package main
import (
 "fmt"
 "mirrorcheck/core"
)
func main() {
 w := core.World{Revision: 41, Active: true, OwnerID: "owner"}
 if !core.%s(w) || core.%s(w) != "owner" { panic("World fields") }
 events := []core.Event{core.%s, core.%s}
 if events[0] != 0 || events[1] != 1 || events[0].String() != %q || !core.%s(events[0]) { panic("Event order") }
 apply := core.%s
 if apply(core.%s{F0: w, F1: 1}) != 42 || apply(core.%s{}) != 0 { panic("Change constructors") }
 fmt.Println("mirrors ok")
}
`, functions["world"], functions["decideFn"], events[0].Name, events[1].Name, events[0].Source, functions["eventWake"],
		functions["changeWorldWrite"], changes[0].Name, changes[1].Name))
}

func TestMirrorExportCollisionDiscardsPartialPackage(t *testing.T) {
	program := mirrorProgram(t, map[string]string{"main.gt": `package policy
type World = World { active: Bool }
func world(w World) Bool { w.active }
func worldFn(w World) Bool { w.active }
`})
	pkg, err := GeneratePackage(program, "core", "", Options{})
	if err == nil || !strings.Contains(err.Error(), "Go export name collision: WorldFn") {
		t.Fatalf("collision diagnostic = %v", err)
	}
	if !reflect.DeepEqual(pkg, GeneratedPackage{}) {
		t.Fatal("failed generation returned a partial package")
	}
}
