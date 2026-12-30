package main

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	v "github.com/reoring/go4t/verify/discovery"
)

func TestDiscoverDefaultAndDeterminism(t *testing.T) {
	dir := toolsModule(t)
	text := cegarSource(t, "../../../examples/discovery/requests.gt")
	toolsWrite(t, filepath.Join(dir, "model.gt"), text)
	r := discoverTestCLI(t, dir, "DISCOVERED", "--emit-proof", "proof")
	if !slices.ContainsFunc(r.Laws, func(l v.Law) bool { return l.Kind == v.Conservation }) || !slices.ContainsFunc(r.Laws, func(l v.Law) bool { return l.Kind == v.Balance }) {
		t.Fatalf("expected a conserved level and event-local balances: %+v", r.Laws)
	}
	discoverTestOrdinary(t, dir)
	discoverTestCLI(t, dir, "PROVED", "--check", "proof")
	discoverTestCLI(t, dir, "DISCOVERED", "--emit-proof", "again")
	for _, file := range []string{"evidence.json", "model.gt.proof.gt"} {
		get := func(path string) string {
			b, err := os.ReadFile(filepath.Join(dir, path, file))
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
		if get("proof") != get("again") {
			t.Fatalf("non-deterministic %s", file)
		}
	}
	for _, args := range [][]string{{"--family", "bad"}, {"--emit-proof", "proof"}, {"--check", "proof", "--find-exceptions"}, {"--suggest-repairs"}, {"--baseline", "proof", "--require", "other"}, {"--emit-discovery", "work", "--emit-proof", "work"}, {"--max-terms", "0"}} {
		discoverTestReject(t, dir, args...)
	}
	discoverTestCLI(t, dir, "BOUNDED", "--timeout", "1ns")
	discoverTestCLI(t, dir, "BOUNDED", "--proof-limit", "1")
}

func TestDiscoverDeltaControl(t *testing.T) {
	dir := toolsModule(t)
	const source = `package shift
 type State = {x: Int, y: Int, z: Int}
 type Event = Shift | Wait
 func initial() State { State(0, 0, 7) }
 func step(s State, e Event) State {
  match e {
    Shift => s{x: s.x + (-9223372036854775807 - 1), y: s.y - 1}
    Wait => s
  }
 }
 `
	file := toolsWrite(t, filepath.Join(dir, "model.gt"), source)
	discoverTestCLI(t, dir, "DISCOVERED", "--family", "conservation", "--emit-proof", "old")
	// The normalized integral direction now exceeds int64. Reproving the
	// original fixed modular equation still succeeds in both field orders.
	text := strings.Replace(source, "s.y - 1", "s.y + 1", 1)
	toolsWrite(t, file, text)
	r := discoverTestCLI(t, dir, "PRESERVED", "--family", "conservation", "--baseline", "old", "--emit-discovery", "transport")
	if len(r.Laws) != 2 {
		t.Fatalf("discovery miss caused loss: %+v", r)
	}
	discoverTestCLI(t, dir, "DISCOVERED", "--family", "conservation", "--emit-proof", "new")
	toolsWrite(t, file, strings.NewReplacer("x: Int, y: Int", "y: Int, x: Int", "Shift | Wait", "Wait | Shift").Replace(source))
	discoverTestCLI(t, dir, "PRESERVED", "--family", "conservation", "--baseline", "old")
	toolsWrite(t, file, strings.Replace(text, "s.y + 1", "s.y", 1))
	result := discoverTestCLI(t, dir, "PRESERVED", "--family", "conservation", "--baseline", "new")
	for _, c := range result.Comparisons {
		if c.Status == "NEW" && c.Witness != nil && slices.Equal(c.Witness.Events, []string{"Shift"}) {
			return
		}
	}
	t.Fatalf("expected new y invariant refuted by old Shift: %+v", result.Comparisons)
}

func TestDiscoverAllocationModel(t *testing.T) {
	dir := toolsModule(t)
	file := toolsWrite(t, filepath.Join(dir, "model.gt"), cegarSource(t, "discovery/allocation/model.gt"))
	r := discoverTestCLI(t, dir, "DISCOVERED", "--family", "guarded", "--emit-proof", "proof")
	want := []v.Literal{{Field: 5, Value: 1}, {Field: 6, Value: 0}}
	if !slices.ContainsFunc(r.Laws, func(l v.Law) bool {
		return discoverTestEquation(l, v.Guarded, 0, 1, 1, -1, 0, 1) && reflect.DeepEqual(l.Guard, want)
	}) {
		t.Fatalf("missing initialized && !recovering allocation equation: %+v", r)
	}
	discoverTestOrdinary(t, dir)
	discoverTestCLI(t, dir, "PROVED", "--check", "proof")
	toolsWrite(t, file, strings.Replace(cegarSource(t, "discovery/allocation/model.gt"), "Resume => if s.recovering { State(7,", "Resume => if s.recovering { State(6,", 1))
	discoverTestCLI(t, dir, "LOST", "--baseline", "proof", "--family", "guarded").loss(t, "Boot", "Fault", "Resume")
}
