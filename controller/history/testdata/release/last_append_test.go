package release_test

import (
	"encoding/json"
	"fmt"
	"math/bits"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"example.org/consumer/model"
	v5 "example.org/consumer/v5/operator"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/reach"
)

var appends = [...]model.Event{model.EventApprove, model.EventPublish, model.EventRevoke, model.EventWithdraw}

const lastPermissions = 1<<(len(phases)*len(appends)) - 1

func appendBit(s model.CoreState, e model.Event) permissions {
	return 1 << (slices.Index(phases[:], s)*len(appends) + slices.Index(appends[:], e))
}

// Neither the old reserve rule nor the replacement catalogue is consulted.
// Non-append operations and the first 63 positions are identical for every table.
func lastTransition(replace, table permissions) transition {
	c := model.Contract{Guard: model.GuardSameGrant}
	return func(s model.State, e model.Event) model.State {
		last := s.Used.High == model.DigitD7 && s.Used.Low == model.DigitD7
		admit := !last || !slices.Contains(appends[:], e) || table&appendBit(s.Phase, e) != 0
		return model.ApplyWithAdmission(s, e, c, replace.allows(s.Phase), admit)
	}
}

func cannotExit(strict bool) func(transition) func(model.State) bool {
	return func(step transition) func(model.State) bool {
		return func(s model.State) bool {
			if s.Phase == model.CoreStateLive {
				return step(s, model.EventWithdraw).Phase != model.CoreStateWaiting
			}
			return strict && s.Phase == model.CoreStateApproved && step(s, model.EventRevoke).Phase != model.CoreStateWaiting && step(s, model.EventWithdraw).Phase != model.CoreStateWaiting
		}
	}
}

// Enumerate comparisons over the current phase, event or generated next
// phase. Require an exact fit to all twelve decisions, not just witnesses.
func appendExpression(t *testing.T, table permissions) string {
	t.Helper()
	states := []v5.State{v5.StateWaiting, v5.StateApproved, v5.StateLive}
	events := []v5.Event{v5.EventApprove, v5.EventPublish, v5.EventRevoke, v5.EventWithdraw}
	for _, term := range []string{"s", "e", "core.step(s, e)"} {
		var values []string
		masks := map[string]permissions{}
		for i, s := range states {
			for j, e := range events {
				key := s.String()
				switch term {
				case "e":
					key = e.String()
				case "core.step(s, e)":
					key = v5.Step(s, e).String()
				}
				if masks[key] == 0 {
					values = append(values, key)
				}
				masks[key] |= appendBit(phases[i], appends[j])
			}
		}
		for _, v := range values {
			switch table {
			case masks[v]:
				return term + " == core." + v
			case lastPermissions ^ masks[v]:
				return term + " != core." + v
			}
		}
	}
	t.Fatalf("no single comparison expresses %012b", table)
	return ""
}

func compileLast(t *testing.T, name string, strict bool, replace, table permissions) reach.Report {
	t.Helper()
	dir := "last/" + name
	must(t, os.CopyFS(dir, os.DirFS("system")))
	must(t, os.WriteFile(dir+"/contract.gt", []byte("package system\n\nfunc contract() Contract {\n  Contract(Mutable, true, SameGrant)\n}\n"), 0600))
	must(t, os.WriteFile(dir+"/policy.gt", []byte(replacementSource(replace, true)), 0600))
	var src strings.Builder
	expr := appendExpression(t, table)
	fmt.Fprintf(&src, "package system\n\nimport \"core\"\n\nfunc allowLastAppend(s core.State, e core.Event) Bool {\n  %s\n}\n", expr)
	extra := "false"
	if strict {
		extra = "s.phase == core.Approved && step(s, Revoke).phase != core.Waiting && step(s, Withdraw).phase != core.Waiting"
	}
	fmt.Fprintf(&src, "\nfunc unfinished(s State) Bool {\n  %s\n}\n", extra)
	for _, s := range phases {
		for _, e := range appends {
			fmt.Fprintf(&src, "\nlaw last%s%s() {\n  allowLastAppend(core.%s, core.%s) == %t\n} proof {\n  refl\n}\n", s, e, s, e, table&appendBit(s, e) != 0)
		}
	}
	must(t, os.WriteFile(dir+"/last.gt", []byte(src.String()), 0600))
	t.Logf("%s: %s (%d/12)", name, expr, bits.OnesCount(uint(table)))
	return checkWorld(t, dir, "evidence/last/"+name)
}

func TestLastAppendSynthesis(t *testing.T) {
	limits := verify.Limits{States: 100000, Depth: -1}
	replacement, err := synthesizeReplacement(t.Context(), limits)
	must(t, err)
	replace := replacement[len(replacement)-1].Table
	var reserve permissions
	for _, s := range phases {
		reserve |= appendBit(s, model.EventWithdraw)
	}
	baseline := compileLast(t, "withdraw-only", true, replace, reserve)
	if !baseline.Success() {
		t.Fatal("old rule failed", baseline)
	}
	reference := lastReference(t, replace)
	for _, strict := range []bool{false, true} {
		name := "withdrawable"
		if strict {
			name = "cancellable"
		}
		rounds, err := synthesizePermissions(t.Context(), limits, lastPermissions, func(p permissions) transition { return lastTransition(replace, p) }, cannotExit(strict))
		must(t, err)
		best := rounds[len(rounds)-1]
		if reserve&^best.Table != 0 || best.Table == reserve {
			t.Fatalf("%s did not strictly extend withdrawal-only", name)
		}
		compiled := compileLast(t, name, strict, replace, best.Table)
		if !compiled.Success() || !reflect.DeepEqual(compiled, best.Report) {
			t.Fatalf("%s: compiled report differs: %+v / %+v", name, compiled, best.Report)
		}
		var passing []permissions
		for p := permissions(0); p <= lastPermissions; p++ {
			if reference.accepts(p, strict) {
				passing = append(passing, p)
				if p&^best.Table != 0 {
					t.Fatalf("missed more permissive input in %012b", p)
				}
			}
		}
		if !slices.Contains(passing, best.Table) {
			t.Fatalf("reference rejected %012b", best.Table)
		}
		// Negative controls: an empty log budget is not the only failure.
		// Denying every last event strands Live one step *before* the cap.
		noStop := reserve &^ appendBit(model.CoreStateLive, model.EventWithdraw)
		approveLast := reserve | appendBit(model.CoreStateWaiting, model.EventApprove)
		if slices.Contains(passing, noStop) || slices.Contains(passing, approveLast) == strict {
			t.Fatalf("%s missed boundary controls", name)
		}
		for _, s := range phases {
			if s == model.CoreStateLive {
				continue
			}
			blocked := reserve &^ appendBit(s, model.EventWithdraw)
			if slices.Contains(passing, blocked) == (strict && s == model.CoreStateApproved) {
				t.Fatalf("%s wrong cancellation check in %s", name, s)
			}
		}
		left, replays := lastPermissions+1, 0
		for _, r := range rounds {
			for _, p := range r.Rejected {
				if reference.accepts(p, strict) {
					t.Fatalf("excluded valid table %012b", p)
				}
			}
			if r.Witness != "" {
				path := r.Report.Sites[r.Witness].Witness.Events
				if len(path) != 64 {
					t.Fatalf("expected full-history failure, got %v", path)
				}
				replays += left
				left -= len(r.Rejected)
				t.Logf("%s: %012b failed at %v after %d events; %d eliminated, %d left", name, r.Table, path[61:], len(path), len(r.Rejected), left)
			}
		}
		t.Logf("%s: valid=%d, closures=%d, replays=%d, greatest=%012b states=%d edges=%d", name, len(passing), len(rounds), replays, best.Table, compiled.States, compiled.Edges)
		data, err := json.MarshalIndent(struct {
			Rounds []refinement  `json:"rounds"`
			Valid  []permissions `json:"valid"`
		}{rounds, passing}, "", "  ")
		must(t, err)
		must(t, os.WriteFile("last/"+name+".json", append(data, '\n'), 0600))
	}
}
