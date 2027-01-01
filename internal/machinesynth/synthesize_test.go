package machinesynth

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func fixture(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestHistoryMachines(t *testing.T) {
	for _, tc := range []struct {
		name   string
		counts Counts
		goal   []string
		want   func(string) string
	}{
		{"publication", Counts{729, 540, 1}, []string{"Approve", "Publish"}, func(history string) string {
			_, later, approved := strings.Cut(history, "A")
			if !approved {
				return "Waiting"
			}
			if strings.Contains(later, "P") {
				return "Live"
			}
			return "Approved"
		}},
		{"configmap", Counts{16, 12, 1}, []string{"Toggle"}, func(history string) string {
			if strings.Count(history, "T")%2 == 1 {
				return "Enabled"
			}
			return "Paused"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := Synthesize(context.Background(), fixture(t, tc.name+".gt"))
			if err != nil {
				t.Fatal(err)
			}
			ir := result.IR
			data, err := json.MarshalIndent(ir, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			if string(data)+"\n" != fixture(t, tc.name+".ir.json") {
				t.Fatalf("machine differs from research IR:\n%s", data)
			}
			if result.Search != tc.counts || !slices.Equal(result.History.Goal, tc.goal) ||
				result.History.States != uint64(len(ir.Types.State)) || result.History.Edges != uint64(len(ir.Rows)) {
				t.Fatalf("search %+v history %+v", result.Search, result.History)
			}
			// Exhaust the short histories independently of the model predicates.
			// Use the final Go exports, not IR evaluation or the selected table.
			d := domains{States: ir.Types.State, Events: ir.Types.Event}
			got, err := runImplementation(context.Background(), d, result.Source)
			if err != nil {
				t.Fatal(err)
			}
			checked := 0
			var walk func(string, int)
			walk = func(path string, state int) {
				if want := tc.want(path); d.States[state] != want {
					t.Fatalf("history %q: got %s, want %s", path, d.States[state], want)
				}
				checked++
				if len(path) < 6 {
					for i, event := range d.Events {
						walk(path+event[:1], got.Next[state*len(d.Events)+i])
					}
				}
			}
			walk("", got.Initial)
			if checked != 127 {
				t.Fatalf("checked %d histories", checked)
			}
			t.Logf("%+v history=%+v rows=%d traces=%d", result.Search, result.History, len(ir.Rows), checked)
		})
	}
}

func TestHistoryMachineChecksExecutedSelection(t *testing.T) {
	ctx := context.Background()
	o, err := loadOracle(ctx, fixture(t, "configmap.gt"))
	if err != nil {
		t.Fatal(err)
	}
	selected, _, err := solve(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{"initial", "step(Paused, Refresh)"} {
		t.Run(change, func(t *testing.T) {
			// Even a replacement with valid proofs for its own rows must fail.
			ir := o.finiteIR(selected)
			if change == "initial" {
				ir.Machine.Initial = "Enabled"
			} else {
				ir.Rows[1][2] = "Enabled"
			}
			code, err := ir.emit()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := certify(ctx, o, selected, code); err == nil || !strings.Contains(err.Error(), change+" mismatch") {
				t.Fatalf("wanted an execution mismatch, got %v", err)
			} else {
				t.Log(err)
			}
		})
	}
	// A correct export compared with its own selection still needs the
	// original monitor. Invert the receipt so Toggle no longer records odd.
	ir := o.finiteIR(selected)
	code, err := ir.emit()
	if err != nil {
		t.Fatal(err)
	}
	clear(o.Receipt)
	if _, err := certify(ctx, o, selected, code); err == nil {
		t.Fatal("accepted a machine that violates the history monitor")
	} else {
		t.Log(err)
	}
}

func TestHistoryMachineRejectsIncompleteRequirements(t *testing.T) {
	original := fixture(t, "publication.gt")
	for _, tc := range []struct{ old, replacement, want string }{
		{"s != Approved || next != Waiting", "true", "UNDERSPECIFIED"},
		{"prior || (s == Waiting && e == Approve && next == Approved)", "false", "CONFLICT"},
		{"Approve | Publish", "Approve | Publish | Return | Remove | Release", "BOUNDED"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			input := strings.Replace(original, tc.old, tc.replacement, 1)
			result, err := Synthesize(context.Background(), input)
			if result != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %s with no artifact, got %v: %v", tc.want, result, err)
			}
			t.Log(err)
		})
	}
}

func TestHistoryMachineFollowsNamedConstructors(t *testing.T) {
	input := strings.NewReplacer("Paused | Enabled", "Active | Idle", "Toggle | Refresh", "Keep | Flip",
		"Paused", "Idle", "Enabled", "Active", "Toggle", "Flip", "Refresh", "Keep").Replace(fixture(t, "configmap.gt"))
	result, err := Synthesize(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	want := [][3]string{{"Active", "Keep", "Active"}, {"Active", "Flip", "Idle"}, {"Idle", "Keep", "Idle"}, {"Idle", "Flip", "Active"}}
	if result.IR.Machine.Initial != "Idle" || !slices.Equal(result.IR.Rows, want) || !slices.Equal(result.History.Goal, []string{"Flip"}) {
		t.Fatalf("initial or event binding changed: %+v, %+v", result.IR, result.History)
	}
}

func TestHistoryMachineRejectsNonPortableNames(t *testing.T) {
	for _, name := range []string{"", "State", "Event", "Turn", "Go_now", "État", "zero"} {
		d := domains{States: []string{name}, Events: []string{"Turn"}}
		if err := d.validateNames(); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	if err := (domains{States: []string{"V2"}, Events: []string{"Turn"}}).validateNames(); err != nil {
		t.Fatal(err)
	}
}
