package release_test

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	v5 "example.org/consumer/v5/operator"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/reach"
)

// The only operations that spend a slot are accepted primary appends.
// External operations do not change phase or capacity. Their safety is
// checked again on the complete model after compiling the selected rule.
const historyLimit = 64

var releaseStates = [...]v5.State{v5.StateWaiting, v5.StateApproved, v5.StateLive}
var releaseEvents = [...]v5.Event{v5.EventApprove, v5.EventPublish, v5.EventRevoke, v5.EventWithdraw}

type capacityLayer struct {
	Viable [len(releaseStates)]bool                     `json:"viable"`
	Allow  [len(releaseStates)][len(releaseEvents)]bool `json:"allow"`
}

type schedule [historyLimit + 1]capacityLayer

// Work backwards from a full log. A source is viable only if every
// required escape (and optionally publication) still has an enabled edge.
// At an already nonviable source keep safe recovery edges; they do not
// retroactively make that source viable or authorize entering it.
func deriveSchedule(publish bool) schedule {
	var result schedule
	for left := range result {
		layer := &result[left]
		for _, s := range releaseStates {
			if left > 0 {
				for _, e := range releaseEvents {
					next := v5.Step(s, e)
					layer.Allow[s][e] = next != s && result[left-1].Viable[next]
				}
			}
			can := func(e v5.Event, target v5.State) bool { return layer.Allow[s][e] && v5.Step(s, e) == target }
			switch s {
			case v5.StateWaiting:
				layer.Viable[s] = true
			case v5.StateApproved:
				cancel := can(v5.EventRevoke, v5.StateWaiting) || can(v5.EventWithdraw, v5.StateWaiting)
				layer.Viable[s] = cancel && (!publish || can(v5.EventPublish, v5.StateLive))
			case v5.StateLive:
				layer.Viable[s] = can(v5.EventWithdraw, v5.StateWaiting)
			}
		}
	}
	return result
}

// Compress the computed relation only when all changing edges into each
// destination have the same threshold and there are no gaps above it.
func (p *schedule) expression(t *testing.T) string {
	t.Helper()
	var guards []string
	for _, target := range releaseStates {
		minimum := -1
		for left, layer := range p {
			for _, s := range releaseStates {
				for _, e := range releaseEvents {
					if s == target || v5.Step(s, e) != target {
						continue
					}
					if minimum < 0 && layer.Allow[s][e] {
						minimum = left
					}
				}
			}
		}
		if minimum < 1 {
			t.Fatalf("no positive threshold for %s", target)
		}
		for left, layer := range p {
			for _, s := range releaseStates {
				for _, e := range releaseEvents {
					if s != target && v5.Step(s, e) == target && layer.Allow[s][e] != (left >= minimum) {
						t.Fatalf("cannot compress %s/%s at %d", s, e, left)
					}
				}
			}
		}
		if minimum > 1 {
			guards = append(guards, fmt.Sprintf("(next != core.%s || left >= %d)", target, minimum))
		}
	}
	return "left > 0 && next != s && " + strings.Join(guards, " && ")
}

// A numeric input keeps the generated decision readable. Reachability uses
// the existing finite Count. Check their composition on every input.
func (p *schedule) source(t *testing.T, publish bool) string {
	t.Helper()
	var src strings.Builder
	src.WriteString("package system\n\nimport \"core\"\n\nfunc _digit(d Digit) Int {\n  match d {\n")
	for i := range 8 {
		fmt.Fprintf(&src, "    D%d => %d\n", i, i)
	}
	src.WriteString("  }\n}\n\n")
	fmt.Fprintf(&src, `func allowAppend(s core.State, e core.Event, left Int) Bool {
  let next = core.step(s, e)
  %s
}

func admit(s core.State, e core.Event, used Count) Bool {
  let left = if used.full { 0 } else { 64 - (8 * _digit(used.high) + _digit(used.low)) }
  allowAppend(s, e, left)
}

func unfinished(s State) Bool {
  let blocked = step(s, Revoke).phase != core.Waiting && step(s, Withdraw).phase != core.Waiting
  s.phase == core.Approved && (blocked%s)
}
`, p.expression(t), map[bool]string{true: " || step(s, Publish).phase != core.Live"}[publish])
	for left, layer := range p {
		used := historyLimit - left
		for _, s := range releaseStates {
			for _, e := range releaseEvents {
				fmt.Fprintf(&src, "\nlaw decision%d%s%s() {\n  admit(core.%s, core.%s, Count(D%d, D%d, %t)) == %t\n} proof {\n  refl\n}\n", left, s, e, s, e, used/8%8, used%8, left == 0, layer.Allow[s][e])
			}
		}
	}
	return src.String()
}

func compileSchedule(t *testing.T, name string, p *schedule, requirePublish bool, replace permissions) reach.Report {
	t.Helper()
	dir := "capacity/" + name
	must(t, os.CopyFS(dir, os.DirFS("system")))
	must(t, os.Remove(dir+"/last.gt"))
	must(t, os.WriteFile(dir+"/contract.gt", []byte("package system\n\nfunc contract() Contract {\n  Contract(Mutable, true, SameGrant)\n}\n"), 0600))
	must(t, os.WriteFile(dir+"/policy.gt", []byte(replacementSource(replace, true)), 0600))
	must(t, os.WriteFile(dir+"/admission.gt", []byte(p.source(t, requirePublish)), 0600))
	data, err := json.MarshalIndent(p, "", "  ")
	must(t, err)
	must(t, os.WriteFile(dir+"/table.json", append(data, '\n'), 0600))
	return checkWorld(t, dir, "evidence/capacity/"+name)
}

func TestCapacitySynthesis(t *testing.T) {
	rounds, err := synthesizeReplacement(t.Context(), verify.Limits{States: 100000, Depth: -1})
	must(t, err)
	replace := rounds[len(rounds)-1].Table
	cancel, complete := deriveSchedule(false), deriveSchedule(true)
	for _, tc := range []struct {
		name    string
		table   *schedule
		publish bool
	}{{"cancel", &cancel, false}, {"complete", &complete, true}} {
		checkSchedule(t, tc.table, tc.publish)
		r := compileSchedule(t, tc.name, tc.table, tc.publish, replace)
		if !r.Success() {
			t.Fatalf("%s: %+v", tc.name, r)
		}
		t.Logf("%s: %s states=%d edges=%d", tc.name, tc.table.expression(t), r.States, r.Edges)
	}
	// Reuse A's exact decisions under B's stronger obligations. The failing
	// prefix must be reachable without padding the log with no-ops.
	bad := compileSchedule(t, "cancel-under-complete", &cancel, true, replace)
	issue := bad.Sites["unreachable stranded"]
	if issue.Status != reach.Violated || issue.Witness == nil || len(issue.Witness.Events) != 63 {
		t.Fatalf("missing approval with one slot left: %+v", bad)
	}
	var history strings.Builder
	for _, e := range issue.Witness.Events {
		code, ok := map[string]string{"Approve": "A", "Publish": "P", "Revoke": "R", "Withdraw": "W"}[e]
		if !ok {
			t.Fatalf("unexpected event %s", e)
		}
		history.WriteString(code)
	}
	prefix := history.String()
	if replaySchedule(t, &cancel, prefix) != v5.StateApproved || replaySchedule(t, &complete, prefix[:62]) != v5.StateWaiting || complete[2].Allow[v5.StateWaiting][v5.EventApprove] {
		t.Fatalf("not an approval boundary: %s", prefix)
	}
	t.Logf("stronger requirement rejected old policy: %s", prefix)
}
