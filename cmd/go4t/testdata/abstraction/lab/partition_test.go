package lab

import (
	"slices"
	"testing"

	m "go4trun/refinement"
)

func experimentA(t *testing.T) {
	partitionWorker(t, false)
	partitionWorker(t, true)

	// The selectors reach every state and behave identically from each.
	// Only the last slot can separate two rows, even after a long prefix.
	work := []Edge{
		{To: -1}, {To: 1},
		{To: 2, Output: "issue;ack"}, {To: 3, Output: "ack;issue"},
		{To: 4, Output: "issue;ack", Taken: true}, {To: -1},
	}
	loops := Graph{
		Events: []string{"silent", "forward", "reverse", "credited", "copy", "work"},
		Labels: make([]Label, len(work)), Edges: make([][]Edge, len(work)),
	}
	for i, e := range work {
		loops.Edges[i] = []Edge{{To: 1}, {To: 2}, {To: 3}, {To: 4}, {To: 5}, e}
	}
	partitionTiny(t, "disabled/silent/ordered/credited loops", loops, 1)
	partitionTiny(t, "event order and embedded delimiters", Graph{
		Events: []string{"left", "right"}, Labels: make([]Label, 3),
		Edges: [][]Edge{
			{{To: 1, Output: "a|b"}, {To: 2, Output: "c"}},
			{{To: 1, Output: "a"}, {To: 2, Output: "b|c"}},
			{{To: 1, Output: "c"}, {To: 2, Output: "a|b"}},
		},
	}, 1)

	// States 0 and 1 first disagree after three ticks. States 4 and 5
	// alternate forever with identical observations.
	chain := Graph{
		Events: []string{"tick"}, Labels: []Label{{}, {}, {}, {}, {Safe: true}, {Safe: true}},
		Edges: [][]Edge{{{To: 1}}, {{To: 2}}, {{To: 3}}, {{To: 4}}, {{To: 5}}, {{To: 4}}},
	}
	partitionTiny(t, "three-tick separator", chain, 3)
	partitionTiny(t, "empty-word observations", Graph{
		Events: chain.Events, Edges: chain.Edges,
		Labels: []Label{{}, {Safe: true}, {Trigger: true}, {Goal: true}, {Enabled: 1}, {Observation: "visible"}},
	}, 0)
}

func partitionWorker(t *testing.T, runningOnly bool) {
	t.Helper()
	src, states := worker(runningOnly)
	g := src.Graph()
	p := refine(g)
	step := func(i int, event m.Input, want string) int {
		t.Helper()
		j := slices.Index(g.Events, event.String())
		detail, abstract := g.Edges[i][j], p.Q.Edges[p.Class[i]][j]
		if detail.To < 0 || detail.Output != want || abstract != (Edge{To: p.Class[detail.To], Output: want}) {
			t.Fatalf("runningOnly=%t %v + %v: want %q, detail=%+v quotient=%+v", runningOnly, states[i], event, want, detail, abstract)
		}
		return detail.To
	}
	quiet := marks(m.Trace{})
	send := marks(m.Trace{Marks: []m.Mark{m.MarkSendWork}, Calls: 1})
	stop := marks(m.Trace{Marks: []m.Mark{m.MarkStopWorker}, Calls: 1})
	seal := marks(m.Trace{Marks: []m.Mark{m.MarkSealGate}, Calls: 1})
	commit := marks(m.Trace{Marks: []m.Mark{m.MarkReceiveWork, m.MarkCommitWork, m.MarkAckWork}})
	reject := marks(m.Trace{Marks: []m.Mark{m.MarkReceiveWork, m.MarkRejectWork}})

	awake := step(0, m.InputWake, quiet)
	sealed := step(0, m.InputSeal, seal)
	sealedAwake := step(sealed, m.InputWake, quiet)
	if states[0].Worker.Mode != m.ModeWaiting || states[awake].Worker.Mode != m.ModeRunning ||
		(p.Class[0] != p.Class[awake]) != runningOnly || sealed == sealedAwake || p.Class[sealed] != p.Class[sealedAwake] {
		t.Fatalf("runningOnly=%t: incorrect Wake classes open=%d/%d sealed=%d/%d", runningOnly, p.Class[0], p.Class[awake], p.Class[sealed], p.Class[sealedAwake])
	}
	pending := step(awake, m.InputSend, send)
	active := step(pending, m.InputArrive, commit)
	if !states[pending].Worker.Pending || !states[active].Shared.Active || p.Class[pending] == p.Class[awake] || p.Class[pending] == p.Class[active] {
		t.Fatal("Send must leave observable pending work until Arrive commits it")
	}
	if runningOnly {
		// Waiting and active are both silent on Send, but Wake;Send
		// issues work from Waiting only.
		if step(0, m.InputSend, quiet) != 0 || step(step(active, m.InputWake, quiet), m.InputSend, quiet) != active || p.Class[0] == p.Class[active] {
			t.Fatal("lost two-step Wake;Send distinction")
		}
	} else if p.Class[step(0, m.InputSend, send)] != p.Class[pending] {
		t.Fatal("Wake should be redundant before Send")
	}

	stoppedPending := step(pending, m.InputStop, stop)
	sealedPending := step(pending, m.InputSeal, seal)
	if p.Class[stoppedPending] == p.Class[sealedPending] ||
		step(stoppedPending, m.InputArrive, reject) != step(awake, m.InputStop, stop) ||
		step(sealedPending, m.InputArrive, reject) != sealedAwake ||
		step(stoppedPending, m.InputSeal, seal) != step(sealedPending, m.InputStop, stop) {
		t.Fatal("Stop and Seal are distinct fences: each must reject, not recall, pending work")
	}

	// Compare relations, not class numbers. The hand summary misses just
	// the initial Waiting/Running distinction when Send requires Running.
	hand := make([]m.Summary, len(states))
	groups := make(map[m.Summary]bool)
	for i, s := range states {
		hand[i] = m.ProjectLocal(s)
		groups[hand[i]] = true
		for j, other := range hand[:i] {
			wantSame := hand[i] == other && !(runningOnly && i == awake && j == 0)
			if (p.Class[i] == p.Class[j]) != wantSame {
				t.Fatalf("runningOnly=%t: %v vs %v, ProjectLocal=%v/%v classes=%d/%d", runningOnly, s, states[j], hand[i], other, p.Class[i], p.Class[j])
			}
		}
	}
	t.Logf("A worker runningOnly=%t: %d states, %d edges -> %d classes in %d strict rounds (ProjectLocal %d); Wake open %d->%d sealed %d->%d; pending Stop/Seal %d/%d",
		runningOnly, len(states), len(states)*len(g.Events), len(p.Q.Labels), p.Rounds, len(groups), p.Class[0], p.Class[awake], p.Class[sealed], p.Class[sealedAwake], p.Class[stoppedPending], p.Class[sealedPending])
}

// Check the definition directly for a proposed equivalence relation. No
// signatures or refinement rounds are involved in this test.
func partitionStable(g Graph, ids []int) bool {
	for i, id := range ids {
		for j, other := range ids[:i] {
			if id != other {
				continue
			}
			if g.Labels[i] != g.Labels[j] {
				return false
			}
			for e, a := range g.Edges[i] {
				b := g.Edges[j][e]
				if (a.To < 0) != (b.To < 0) || a.Output != b.Output || a.Taken != b.Taken || a.To >= 0 && ids[a.To] != ids[b.To] {
					return false
				}
			}
		}
	}
	return true
}

func partitionTiny(t *testing.T, name string, g Graph, rounds int) {
	t.Helper()
	p := refine(g)
	ids := make([]int, len(g.Labels))
	total, stable, matched := 0, 0, 0
	var visit func(int, int)
	visit = func(i, blocks int) {
		if i < len(ids) {
			// Existing blocks or the next fresh ID: each partition once.
			for id := 0; id <= blocks; id++ {
				ids[i] = id
				visit(i+1, max(blocks, id+1))
			}
			return
		}
		total++
		if !partitionStable(g, ids) {
			return
		}
		stable++
		if slices.Equal(ids, p.Class) {
			matched = blocks
		}
		for u, id := range ids {
			for v, other := range ids[:u] {
				if id == other && p.Class[u] != p.Class[v] {
					t.Fatalf("%s: stable partition %v merges %d/%d split by %v", name, ids, u, v, p.Class)
				}
			}
		}
	}
	visit(0, 0)
	if matched == 0 || len(p.Q.Labels) != matched || len(p.Q.Edges) != matched || !slices.Equal(g.Events, p.Q.Events) || p.Rounds != rounds {
		t.Fatalf("%s: want canonical stable quotient in %d strict rounds, got %+v", name, rounds, p)
	}
	for i, id := range p.Class {
		if p.Q.Labels[id] != g.Labels[i] || len(p.Q.Edges[id]) != len(g.Events) {
			t.Fatalf("%s: wrong label or row width at state %d", name, i)
		}
		for j, want := range g.Edges[i] {
			if want.To >= 0 {
				want.To = p.Class[want.To]
			}
			if got := p.Q.Edges[id][j]; got != want {
				t.Fatalf("%s: state %d event %s: got %+v, want %+v", name, i, g.Events[j], got, want)
			}
		}
	}
	t.Logf("A %s: %d partitions, %d stable, coarsest %v in %d strict rounds", name, total, stable, p.Class, p.Rounds)
}
