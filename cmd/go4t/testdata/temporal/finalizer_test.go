package temporal

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/internal/driver"
)

func finalizerGraph(t *testing.T, mutant bool) (graph, func(lasso) error) {
	t.Helper()
	m, err := driver.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	bin := filepath.Join(m.Dir, "go4t-cli")
	if out, err := exec.Command("go", "build", "-o", bin, "../..").CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, out)
	}
	const model = "../../../../controller/finalizer/model"
	source := filepath.Join(model, "lifecycle.gt")
	if mutant {
		// Keep the same Submit attempt and consume the plan, but lose the
		// request before it ever becomes eligible for DeliverClose.
		body, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		branch := []byte("policy.Close => done{closing: true}")
		if bytes.Count(body, branch) != 1 {
			t.Fatal("cannot isolate _submit Close branch")
		}
		source = filepath.Join(m.Dir, "lifecycle.gt")
		if err := driver.WriteNew(source, bytes.Replace(body, branch, []byte("policy.Close => done"), 1)); err != nil {
			t.Fatal(err)
		}
		policy, err := os.ReadFile(filepath.Join(model, "policy/decision.gt"))
		if err != nil {
			t.Fatal(err)
		}
		if err := m.WritePackage("policy", map[string][]byte{"decision.gt": policy}); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(bin, "build", "--emit-go", filepath.Join(m.Dir, "candidate"), "--package", "candidate", source)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("emit %s: %v\n%s", source, err, out)
	}
	ctx := context.Background()
	if err := m.Build(ctx, finDriver); err != nil {
		t.Fatal(err)
	}
	// Transfer each event name once. Next is indexed by the full alphabet,
	// including no-ops and multiple events leading to the same state.
	var data struct {
		Events []string
		Rows   []struct {
			Trigger, Goal, Submit, Closing, Finish bool
			Next                                   []int
		}
	}
	const timeout = 5 * time.Second
	if err := m.RunJSON(ctx, timeout, nil, &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Events) != 15 || (!mutant && len(data.Rows) != 748) {
		t.Fatalf("mutant=%t: %d events, %d states", mutant, len(data.Events), len(data.Rows))
	}
	g := make(graph, len(data.Rows))
	for i, row := range data.Rows {
		n := &g[i]
		n.Trigger, n.Goal = row.Trigger, row.Goal
		n.Edges = make([]edge, len(data.Events))
		for j, event := range data.Events {
			var taken uint64
			switch {
			case event == "Observe":
				taken = bit(0)
			case event == "Submit" && row.Submit:
				taken = bit(1)
			case event == "DeliverClose" && row.Closing:
				taken = bit(2)
			case event == "FinishClose" && row.Finish:
				taken = bit(3)
			}
			n.Edges[j] = edge{Event: event, To: row.Next[j], Taken: taken}
			n.Enabled |= taken
		}
	}
	t.Logf("finalizer mutant=%t: %d safe reachable states, %d labeled transitions", mutant, len(g), len(g)*len(data.Events))
	return g, func(w lasso) error {
		input, err := json.Marshal(w)
		if err != nil {
			return err
		}
		var result string
		if err := m.RunJSON(ctx, timeout, input, &result, "replay"); err != nil {
			return err
		}
		if result != "ok" {
			return fmt.Errorf("finalizer replay: %s", result)
		}
		return nil
	}
}

// Compiled once per candidate in its private module. A replay starts a fresh
// process with just the lasso, not the graph or any BFS state numbers.
const finDriver = `package main

import (
	"encoding/json"
	"fmt"
	"os"

	c "go4trun/candidate"
)

var finEvents = [...]c.Event{
	c.EventObserve, c.EventSubmit, c.EventAuthorize, c.EventDeliverApply,
	c.EventDeliverClose, c.EventFinishClose, c.EventReceiveReply, c.EventLoseReply,
	c.EventDelete, c.EventLoseDatabase, c.EventEditSpec, c.EventReadFailed,
	c.EventRestart, c.EventReplace, c.EventStaleRead,
}

func finGoal(s c.State) bool {
	return s.Owner == c.OwnerReleased || s.Owner == c.OwnerReplacement
}

type finRow struct {
	Trigger, Goal, Submit, Closing, Finish bool
	Next [len(finEvents)]int
}

func finReachable() []finRow {
	initial := c.Initial()
	queue := []c.State{initial}
	ids := map[c.State]int{initial: 0}
	var rows []finRow
	for head := 0; head < len(queue); head++ {
		s := queue[head]
		if !c.Safe(s) {
			panic(fmt.Sprintf("unsafe state %d: %v", head, s))
		}
		// Match _submit's guards: stale Close requests can still be sent,
		// but a stale API Release cannot execute.
		row := finRow{
			Trigger: s.Owner == c.OwnerDeleting,
			Goal: finGoal(s),
			Submit: s.Plan == c.PolicyActionClose ||
				(s.Plan == c.PolicyActionRelease && s.Owner == c.OwnerDeleting && !s.Stale),
			Closing: s.Closing,
			Finish: s.Receipt == c.PolicyReceiptClosing,
		}
		for j, e := range finEvents {
			next := c.Step(s, e)
			id, seen := ids[next]
			if !seen {
				id = len(queue)
				ids[next] = id
				queue = append(queue, next)
			}
			row.Next[j] = id
		}
		rows = append(rows, row)
	}
	return rows
}

func finReplay() error {
	var w struct {
		Prefix, Loop []string
		PendingFrom int
	}
	if err := json.NewDecoder(os.Stdin).Decode(&w); err != nil {
		return err
	}
	if w.PendingFrom < 0 || w.PendingFrom > len(w.Prefix) {
		return fmt.Errorf("trigger index %d outside prefix of length %d", w.PendingFrom, len(w.Prefix))
	}
	if len(w.Loop) == 0 {
		return fmt.Errorf("empty loop")
	}
	events := make(map[string]c.Event, len(finEvents))
	for _, e := range finEvents {
		events[e.String()] = e
	}
	s := c.Initial()
	if !c.Safe(s) {
		return fmt.Errorf("unsafe initial state: %v", s)
	}
	walk := func(part string, path []string, pending bool) error {
		for i, label := range path {
			e, ok := events[label]
			if !ok {
				return fmt.Errorf("unknown event %q at %s[%d]", label, part, i)
			}
			s = c.Step(s, e)
			if !c.Safe(s) {
				return fmt.Errorf("unsafe after %s[%d] %s: %v", part, i, label, s)
			}
			if pending && finGoal(s) {
				return fmt.Errorf("goal after %s[%d] %s: %v", part, i, label, s)
			}
		}
		return nil
	}
	if err := walk("prefix", w.Prefix[:w.PendingFrom], false); err != nil {
		return err
	}
	if s.Owner != c.OwnerDeleting {
		return fmt.Errorf("not Deleting at prefix state %d: %v", w.PendingFrom, s)
	}
	if err := walk("pending prefix", w.Prefix[w.PendingFrom:], true); err != nil {
		return err
	}
	entry := s
	if err := walk("loop", w.Loop, true); err != nil {
		return err
	}
	if s != entry {
		return fmt.Errorf("loop %v not closed: %v -> %v", w.Loop, entry, s)
	}
	return nil
}

func main() {
	out := json.NewEncoder(os.Stdout)
	if len(os.Args) > 1 {
		result := "ok"
		if err := finReplay(); err != nil {
			result = err.Error()
		}
		if err := out.Encode(result); err != nil { panic(err) }
		return
	}
	var events []string
	for _, e := range finEvents {
		events = append(events, e.String())
	}
	if err := out.Encode(struct {
		Events []string
		Rows []finRow
	}{events, finReachable()}); err != nil { panic(err) }
}
`

func TestFinalizerGraph(t *testing.T) {
	for _, mutant := range []bool{false, true} {
		t.Run(fmt.Sprintf("mutant=%t", mutant), func(t *testing.T) {
			g, concrete := finalizerGraph(t, mutant)
			if err := prepare(g); err != nil {
				t.Fatal(err)
			}
			var w lasso
			at := 0
			step := func(event string, taken uint64) {
				t.Helper()
				for _, e := range g[at].Edges {
					if e.Event == event {
						if e.Taken != taken {
							t.Fatalf("after %v, %s credit %b, want %b", w.Prefix, event, e.Taken, taken)
						}
						at = e.To
						w.Prefix = append(w.Prefix, event)
						return
					}
				}
				t.Fatalf("missing %s at %d", event, at)
			}
			loop := func(wantError string, events ...string) {
				t.Helper()
				w.Loop = events
				err := concrete(w)
				if wantError == "" && err != nil || wantError != "" && (err == nil || !strings.Contains(err.Error(), wantError)) {
					t.Fatalf("replay %+v: %v, want error containing %q", w, err, wantError)
				}
			}

			step("Observe", bit(0))
			step("Submit", 0) // Protect
			step("Authorize", 0)
			step("Observe", bit(0))
			step("Submit", 0) // Apply
			step("DeliverApply", 0)
			step("ReceiveReply", 0)
			step("LoseDatabase", 0)
			step("Delete", 0)
			if !g[at].Trigger || g[at].Goal {
				t.Fatal("Delete did not start cleanup")
			}
			w.PendingFrom = len(w.Prefix)
			step("Observe", bit(0))
			loop("", "Restart", "Observe")
			loop("empty loop")
			loop("unknown event", stutter)
			w.PendingFrom--
			loop("not Deleting", "Observe")
			w.PendingFrom++
			if mutant {
				loop("", "Submit", "Observe")
				step("Submit", bit(1))
				if g[at].Enabled != bit(0) {
					t.Fatalf("lost request enabled actions %b", g[at].Enabled)
				}
				return
			}
			loop("not closed", "Submit", "Observe") // same plan, but a request is now in flight
			step("Submit", bit(1))
			step("FinishClose", 0) // no delivery yet
			loop("", "FinishClose")
			step("DeliverClose", bit(2))
			step("LoseReply", 0)
			step("Restart", 0)
			step("DeliverClose", 0) // no duplicate request outstanding
			step("Observe", bit(0))
			step("Submit", 0) // Wait, not cleanup
			loop("", "Observe", "Submit")
			loop("goal after loop[2] Submit", "FinishClose", "Observe", "Submit")
			step("FinishClose", bit(3))
			step("Observe", bit(0))
			step("EditSpec", 0)
			step("Submit", 0) // stale Release
			if !g[at].Trigger || g[at].Goal {
				t.Fatal("stale Release lost protection")
			}
			step("Observe", bit(0))
			step("Submit", bit(1))
			if !g[at].Goal {
				t.Fatal("fresh Release did not complete cleanup after lost reply")
			}
			loop("goal after pending prefix", "Restart")
			step("Replace", 0)
			step("StaleRead", 0)
			step("Submit", 0)
			if !g[at].Goal {
				t.Fatal("replacement is not a goal")
			}
		})
	}
}
