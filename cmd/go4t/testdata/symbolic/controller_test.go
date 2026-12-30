package symbolic

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/internal/driver"
)

const controllerFile = "controller/model.gt"

type controllerFields uint8

const (
	controllerUID controllerFields = 1 << iota
	controllerVersion
	controllerBoth = controllerUID | controllerVersion
)

func (v controllerFields) String() string {
	return [...]string{"none", "uid==observedUID", "version==observedVersion", "UID+version"}[v]
}

func (guards controllerFields) fault() string {
	return [...]string{"", "MissingVersion", "MissingUID", "Correct"}[guards]
}

// Only the monitor sees all mismatches at Bad. Otherwise different is
// restricted to the current view and zero without an observation.
type controllerBlock struct {
	phase            string
	different        controllerFields
	revoked, applied bool
}

type controllerState struct {
	Phase                                             string
	UID, Version, ObservedUID, ObservedVersion        int64
	Revoked, Applied, Replaced, Edited, Safe, History bool
}

func (s controllerState) project(view controllerFields) controllerBlock {
	var different controllerFields
	if s.UID != s.ObservedUID {
		different |= controllerUID
	}
	if s.Version != s.ObservedVersion {
		different |= controllerVersion
	}
	if !s.Safe {
		return controllerBlock{"Bad", different, s.Revoked, s.Applied}
	}
	if s.Phase == "Idle" {
		different = 0
	}
	return controllerBlock{s.Phase, different & view, s.Revoked, s.Applied}
}

// Search heuristic, not the proof. Token changes forget the affected bit
// (including the wraparound edge). At Arrive the receiver and the property
// can disagree only about a hidden bit or a guard removed by a mutation.
func controllerMay(b controllerBlock, e string, view, guards controllerFields) []controllerBlock {
	b.applied = false
	switch e {
	case "Observe":
		if b.phase == "Idle" {
			b.phase = "Cached"
		}
	case "Dispatch":
		if b.phase == "Cached" {
			b.phase = "Flying"
		}
	case "Recreate", "ReuseUID", "Advance":
		bit := controllerUID
		if e == "Advance" {
			bit = controllerVersion
		}
		if b.phase != "Idle" && view&bit != 0 {
			other := b
			other.different ^= bit
			return []controllerBlock{b, other}
		}
	case "Revoke":
		b.revoked = true
	case "Arrive":
		if b.phase == "Flying" {
			b.phase = "Rejected"
			if b.revoked || b.different&guards != 0 {
				break
			}
			var out []controllerBlock
			if guards&^view != 0 {
				out = append(out, b) // a hidden check can still fail
			}
			// Enumerate the monitor's two Boolean tests, never the Ints.
			for diff := range controllerBoth + 1 {
				if diff&view == b.different {
					phase := "Reply"
					if diff != 0 {
						phase = "Bad"
					}
					out = append(out, controllerBlock{phase, diff, false, true})
				}
			}
			return out
		}
	case "Ack", "LoseReply":
		if b.phase == "Reply" {
			b.phase = "Done"
			if e == "LoseReply" {
				b.phase = "Lost"
			}
		}
	case "Restart":
		switch b.phase {
		case "Cached":
			b.phase, b.different = "Idle", 0
		case "Lost":
			b.phase = "Recovering"
		}
	case "Retry":
		if b.phase == "Recovering" {
			b.phase = "Flying"
		}
	}
	return []controllerBlock{b}
}

type controllerEdge struct {
	from, to controllerBlock
	event    string
}

func controllerPath(t *testing.T, view, guards controllerFields) []controllerEdge {
	start := controllerBlock{phase: "Idle"}
	queue := []controllerBlock{start}
	pred := map[controllerBlock]controllerEdge{start: {}}
	var path []controllerEdge
	edges := 0
	for i := 0; i < len(queue); i++ {
		b := queue[i]
		if b.phase == "Bad" {
			if path == nil {
				for b != start {
					path = append(path, pred[b])
					b = pred[b].from
				}
				slices.Reverse(path)
			}
			continue
		}
		for _, e := range [...]string{"Observe", "Dispatch", "Recreate", "Advance", "ReuseUID", "Revoke", "Arrive", "Ack", "LoseReply", "Restart", "Retry"} {
			for _, next := range controllerMay(b, e, view, guards) {
				edges++
				if _, seen := pred[next]; !seen {
					pred[next] = controllerEdge{b, next, e}
					queue = append(queue, next)
				}
			}
		}
	}
	t.Logf("%s view=%s reached=%d edges=%d shortest candidate length=%d", guards.fault(), view, len(queue), edges, len(path))
	return path
}

type controllerReplay func(controllerFields, []string) []controllerState

// Replay through the same compiled step, safe and ghost monitor used by the
// laws. The transport returns the initial state and every intermediate state.
func controllerDetail(t *testing.T) controllerReplay {
	m, err := driver.PrepareBuildModule("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	if out, err := exec.Command(cli, "build", "--emit-go", filepath.Join(m.Dir, "model"), "--package", "model", controllerFile).CombinedOutput(); err != nil {
		t.Fatalf("emit controller: %v: %s", err, out)
	}
	if err := m.Build(context.Background(), `package main
import ("encoding/json"; "os"; m "go4trun/model")
type row struct { m.State; Phase string; Safe, History bool }
func main() {
 f := m.FaultCorrect
 for f.String() != os.Args[1] { f++ }
 s := m.Initial()
 snapshot := func() row { return row{s, s.Phase.String(), m.Safe(s), m.SameHistory(s)} }
 rows := []row{snapshot()}
 for _, name := range os.Args[2:] {
  e := m.EventObserve
  for e.String() != name { e++ }
  s = m.Step(s,e,f)
  rows = append(rows,snapshot())
 }
 if err := json.NewEncoder(os.Stdout).Encode(rows); err != nil { panic(err) }
}`); err != nil {
		t.Fatal(err)
	}
	return func(guards controllerFields, word []string) []controllerState {
		t.Helper()
		var rows []controllerState
		if err := m.RunJSON(context.Background(), 5*time.Second, nil, &rows, append([]string{guards.fault()}, word...)...); err != nil {
			t.Fatal(err)
		}
		if len(rows) != len(word)+1 || rows[0].Phase != "Idle" {
			t.Fatalf("incomplete replay: %v", rows)
		}
		for i, s := range rows {
			want := !s.Applied || (!s.Revoked && s.UID == s.ObservedUID && s.Version == s.ObservedVersion)
			if s.Safe != want || (!s.Safe && i != len(word)) {
				t.Fatalf("wrong monitor or earlier violation at %v: %+v", word[:i], s)
			}
		}
		return rows
	}
}

func controllerSearch(t *testing.T, replay controllerReplay, guards controllerFields) (controllerFields, []string) {
	var view controllerFields
	for {
		path := controllerPath(t, view, guards)
		if path == nil {
			return view, nil
		}
		word := make([]string, len(path))
		for i, edge := range path {
			word[i] = edge.event
		}
		rows := replay(guards, word)
		for i, edge := range path {
			if rows[i].project(view) != edge.from {
				t.Fatalf("candidate diverged before arrival at %v: %+v vs %+v", word[:i], rows[i], edge.from)
			}
		}
		last := path[len(path)-1]
		end := rows[len(word)]
		if !end.Safe {
			if end.project(view) != last.to || end.Revoked || !end.Applied || last.to.different != controllerBoth&^guards {
				t.Fatalf("wrong concrete cause: %v -> %+v", word, end)
			}
			t.Logf("%s COUNTEREXAMPLE first unsafe prefix %v -> %+v", guards.fault(), word, end)
			return view, word
		}

		// Try each unused equality on the actual prefix. Only a split that
		// eliminates this particular monitor outcome earns a new bit.
		prefix := rows[len(word)-1]
		before := view
		for _, bit := range [...]controllerFields{controllerUID, controllerVersion} {
			trial := view | bit
			if trial != view && !slices.Contains(controllerMay(prefix.project(trial), last.event, trial, guards), last.to) {
				t.Logf("spurious %v: alleged mismatch=%s, replay=%+v; discovered %s", word, last.to.different, end, bit)
				view = trial
				break
			}
		}
		if view == before {
			t.Fatalf("no predicate separates %v at %+v", word, prefix)
		}
	}
}

// Route B: forget non-effect controls, retaining the successful phase,
// authority and discovered equalities. Check the whole one-step image, a
// stronger obligation than preservation. No may-table coverage is assumed.
func controllerCertificate(t *testing.T, src string, view, guards controllerFields, failedLaw string) {
	conditions := "!s.revoked"
	if view&controllerUID != 0 {
		conditions += " && sameUID(s)"
	}
	if view&controllerVersion != 0 {
		conditions += " && sameVersion(s)"
	}
	laws := fmt.Sprintf(`
func region(s State) Bool { !s.applied || (%s && s.phase == Reply) }

law regionBase() { region(initial()) }

law regionStep(s State, e Event) { region(step(s, e, %s)) } proof {
  match e {
    Arrive => match s.phase {
      Flying => match s.revoked {
        true => refl
        false => match sameUID(s) { true | false => match sameVersion(s) }
      }
      Idle | Cached | Reply | Lost | Recovering | Done | Rejected => refl
    }
    Observe | Dispatch | Recreate | Advance | ReuseUID | Revoke | Ack | LoseReply | Restart | Retry => match s.phase
  }
}

law regionSafe(s State) { !region(s) || safe(s) } proof {
  match s.applied {
    false => refl
    true => match s.revoked {
      true => refl
      false => match sameUID(s) {
        true | false => match sameVersion(s) { true | false => match s.phase }
      }
    }
  }
}
`, conditions, guards.fault())
	out, code := checkGT(t, src+laws)
	if failedLaw == "" {
		if code != 0 || out != "" {
			t.Fatalf("controller certificate: %s", out)
		}
		t.Logf("go4t check: regionBase, regionStep, regionSafe for %s; firstChange, nextChange, versionABA: Observe Dispatch Advance^2^64 Arrive applies at equal tokens but edited=true", conditions)
		return
	}
	if code != 1 || strings.Count(out, ": law ") != 1 || !strings.Contains(out, "law "+failedLaw+": stuck normal forms differ") || !strings.Contains(out, "LHS: false\nRHS: true") {
		t.Fatalf("expected only %s to reduce to false: %s", failedLaw, out)
	}
	t.Logf("go4t check rejected %s view=%s at %s (false vs true)", guards.fault(), view, failedLaw)
}

func TestControllerRefinement(t *testing.T) {
	t.Log("one-name model, not Kubernetes: applied => !revoked && uid==observedUID && version==observedVersion at arrival; no exactly-once or liveness claim")
	src := source(t, controllerFile)
	replay := controllerDetail(t)
	view, word := controllerSearch(t, replay, controllerBoth)
	if view != controllerBoth || word != nil {
		t.Fatalf("guarded search: view=%s word=%v", view, word)
	}
	controllerCertificate(t, src, view, controllerBoth, "")
	for _, omitted := range [...]controllerFields{controllerUID, controllerVersion} {
		guards := controllerBoth &^ omitted
		controllerCertificate(t, src, view&^omitted, controllerBoth, "regionSafe")
		controllerCertificate(t, src, view, guards, "regionStep")
		_, bad := controllerSearch(t, replay, guards)
		if bad == nil {
			t.Fatalf("%s lost the reachable counterexample", guards.fault())
		}
		good := replay(controllerBoth, bad)[len(bad)]
		if !good.Safe || good.Applied || good.Phase != "Rejected" {
			t.Fatalf("guarded replay %v: %+v", bad, good)
		}
		t.Logf("guarded replay %v rejected: %+v", bad, good)
	}
	controllerSchedules(t, replay)
}

func controllerSchedules(t *testing.T, replay controllerReplay) {
	for _, tc := range []struct {
		word, phase string
		effects     int
	}{
		{"Observe Dispatch Arrive Ack", "Done", 1},
		{"Observe Restart Dispatch Arrive", "Idle", 0},
		{"Observe Dispatch Restart Arrive Ack", "Done", 1},
		{"Observe Recreate Dispatch Arrive", "Rejected", 0},
		{"Observe Dispatch Restart Revoke Arrive", "Rejected", 0},
		{"Observe Dispatch Arrive LoseReply Restart Retry Arrive Ack", "Done", 2},
	} {
		rows := replay(controllerBoth, strings.Fields(tc.word))
		effects := 0
		for _, s := range rows {
			if s.Applied {
				effects++
			}
		}
		end := rows[len(rows)-1]
		if !end.Safe || end.Phase != tc.phase || effects != tc.effects {
			t.Fatalf("%s: effects=%d trace=%+v", tc.word, effects, rows)
		}
		t.Logf("%s -> %s effects=%d", tc.word, end.Phase, effects)
	}

	// Not just three unrelated events: lose the successful reply, change
	// generation, then recover the old snapshot. Delete one cause at a time.
	word := strings.Fields("Observe Dispatch Arrive LoseReply Advance Restart Retry Arrive")
	for _, guards := range [...]controllerFields{controllerUID, controllerBoth} {
		rows := replay(guards, word)
		end := rows[len(word)]
		if !rows[3].Applied || rows[4].Phase != "Lost" || rows[6].Phase != "Recovering" || rows[7].Phase != "Flying" ||
			end.Version != 1 || end.ObservedVersion != 0 || end.UID != end.ObservedUID || end.Revoked ||
			(guards == controllerUID && (end.Safe || !end.Applied)) ||
			(guards == controllerBoth && (!end.Safe || end.Applied || end.Phase != "Rejected")) {
			t.Fatalf("%s recovery: %+v", guards.fault(), rows)
		}
		t.Logf("%s %v first effect acknowledged=false, retry -> %+v", guards.fault(), word, end)
	}
	for _, i := range [...]int{3, 4, 5} {
		shorter := slices.Delete(slices.Clone(word), i, i+1)
		end := replay(controllerUID, shorter)[len(shorter)]
		if !end.Safe || end.Applied != (word[i] == "Advance") {
			t.Fatalf("removing %s: %v -> %+v", word[i], shorter, end)
		}
		t.Logf("MissingVersion without %s: %v safe, retry effect=%t", word[i], shorter, end.Applied)
	}

	aba := strings.Fields("Observe Dispatch Recreate ReuseUID Arrive")
	rows := replay(controllerBoth, aba)
	end := rows[len(aba)]
	if rows[3].UID == rows[3].ObservedUID || !end.Safe || !end.Applied || !end.Replaced || end.Edited || end.History {
		t.Fatalf("UID reuse did not separate equality from identity: %+v", rows)
	}
	t.Logf("same-name ABA %v UID %d -> %d -> %d: token-safe effect violates original identity: %+v", aba, rows[2].UID, rows[3].UID, end.UID, end)
}
