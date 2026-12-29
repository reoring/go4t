package population

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

// One nibble per receiver in ../induction/delivery.gt. Only the first n
// slots participate; the unused suffix stays at the all-false initial value.
type symState [4]uint8

const (
	symClosed uint8 = 1 << iota
	symPending
	symInvalidated
	symVisible
)

type symAction struct {
	actor int
	event string
}

var symEvents = [...]string{"Send", "Fence", "Arrive", "Reopen"}

func symDelivery(s symState, a symAction) symState {
	r := s[a.actor]
	switch a.event {
	case "Send":
		if r&symClosed == 0 {
			s[a.actor] = r&^symInvalidated | symPending
		}
	case "Fence":
		s[a.actor] = symClosed
		if r&symPending != 0 {
			s[a.actor] |= symPending | symInvalidated
		}
	case "Arrive":
		if r&symPending != 0 {
			s[a.actor] = r & symClosed
			if r&symInvalidated == 0 {
				s[a.actor] |= symVisible
			}
		}
	case "Reopen":
		if r&symPending == 0 {
			s[a.actor] &^= symClosed
		}
	}
	return s
}

func symBrokenFence(s symState, a symAction) symState {
	s = symDelivery(s, a)
	if a.event == "Fence" {
		s[a.actor] &^= symInvalidated
	}
	return s
}

func (s symState) safe() bool {
	for _, r := range s {
		if r&symClosed != 0 && r&symVisible != 0 {
			return false
		}
	}
	return true
}

// The finite search uses a Go step. Check its complete one-receiver table
// as closed terms against the actual go4t model, not just its reachable rows.
func TestSymmetryReference(t *testing.T) {
	ref, err := os.ReadFile("../induction/delivery.gt")
	if err != nil {
		t.Fatal(err)
	}
	state := func(bits uint8) string {
		return fmt.Sprintf("State(%t, %t, %t, %t)", bits&symClosed != 0, bits&symPending != 0, bits&symInvalidated != 0, bits&symVisible != 0)
	}
	for _, broken := range []bool{false, true} {
		source, step := string(ref), symDelivery
		if broken {
			source = strings.Replace(source, "invalidated: s.pending", "invalidated: false", 1)
			step = symBrokenFence
		}
		var checks strings.Builder
		checks.WriteString(source)
		fmt.Fprintf(&checks, "\nlaw start() { initial() == %s }\n", state(0))
		for bits := range uint8(16) {
			s := symState{bits}
			fmt.Fprintf(&checks, "law observe%d() { safe(%s) == %t }\n", bits, state(bits), s.safe())
			for _, event := range symEvents {
				next := step(s, symAction{0, event})
				fmt.Fprintf(&checks, "law check%s%d() { step(%s, %s) == %s }\n", event, bits, state(bits), event, state(next[0]))
			}
		}
		file, err := parser.Parse(checks.String())
		if err != nil {
			t.Fatal(err)
		}
		mods, err := modules.LoadStandalone(file)
		if err != nil {
			t.Fatal(err)
		}
		prog, err := types.Check(mods)
		if err != nil {
			t.Fatal(err)
		}
		if errs := laws.CheckProgram(prog); len(errs) != 0 {
			t.Fatal(errs[0])
		}
	}
}

type symModel struct {
	n       int
	initial symState
	step    func(symState, symAction) symState
}

func (s symState) swap(i int) symState {
	s[i], s[i+1] = s[i+1], s[i]
	return s
}

// Check the generators of participant renamings on all 16^n states,
// including unsafe states, not just the representatives reached by BFS.
func (m symModel) equivariance() error {
	for i := range m.n - 1 {
		if m.initial.swap(i) != m.initial {
			return fmt.Errorf("swap %d changes initial state", i)
		}
		ids := [4]int{0, 1, 2, 3}
		ids[i], ids[i+1] = ids[i+1], ids[i]
		for bits := range 1 << (4 * m.n) {
			var s symState
			for j := range m.n {
				s[j] = uint8(bits >> (4 * j) & 15)
			}
			r := s.swap(i)
			if s.safe() != r.safe() {
				return fmt.Errorf("swap %d changes safety of %v", i, s)
			}
			for actor, renamed := range ids[:m.n] {
				for _, e := range symEvents {
					if m.step(s, symAction{actor, e}).swap(i) != m.step(r, symAction{renamed, e}) {
						return fmt.Errorf("swap %d fails at %v actor %d %s", i, s, actor, e)
					}
				}
			}
		}
	}
	return nil
}

func TestSymmetrySpecialParticipant(t *testing.T) {
	m := symModel{n: 2, step: func(s symState, a symAction) symState {
		if a.actor == 0 {
			return symBrokenFence(s, a)
		}
		return symDelivery(s, a)
	}}
	err := m.equivariance()
	if err == nil {
		t.Fatal("accepted a broken fence only for actor 0")
	}
	t.Logf("rejected: %v", err)
}

// Keep exploring past the first violation so both searches expose their
// complete reachable sets. In the quotient, actions name slots, not IDs.
func (m symModel) bfs(quotient bool) (map[symState]struct{}, []symAction) {
	type node struct {
		state  symState
		parent int
		action symAction
	}
	queue := []node{{state: m.initial}}
	seen := map[symState]struct{}{m.initial: {}}
	var trace []symAction
	for head := 0; head < len(queue); head++ {
		s := queue[head].state
		if trace == nil && !s.safe() {
			trace = []symAction{}
			for i := head; i != 0; i = queue[i].parent {
				trace = append(trace, queue[i].action)
			}
			slices.Reverse(trace)
		}
		for actor := range m.n {
			if quotient && actor > 0 && s[actor] == s[actor-1] {
				continue // one successor per distinct local state and event
			}
			for _, e := range symEvents {
				a := symAction{actor, e}
				next := m.step(s, a)
				if quotient {
					slices.Sort(next[:m.n])
				}
				if _, ok := seen[next]; !ok {
					seen[next] = struct{}{}
					queue = append(queue, node{next, head, a})
				}
			}
		}
	}
	return seen, trace
}

// Sort the IDs by their current local states. Equal receivers are
// interchangeable, but a receiver that moves can be addressed again.
func (m symModel) lift(slots []symAction) []symAction {
	s := m.initial
	ids := [4]int{0, 1, 2, 3}
	path := make([]symAction, len(slots))
	for i, a := range slots {
		slices.SortStableFunc(ids[:m.n], func(x, y int) int { return cmp.Compare(s[x], s[y]) })
		path[i] = symAction{ids[a.actor], a.event}
		s = m.step(s, path[i])
	}
	return path
}

func TestSymmetryDelivery(t *testing.T) {
	for _, tc := range []struct{ n, labeled, orbits int }{{1, 6, 6}, {2, 36, 21}, {3, 216, 56}, {4, 1296, 126}} {
		for _, broken := range []bool{false, true} {
			m := symModel{n: tc.n, step: symDelivery}
			if broken {
				m.step = symBrokenFence
			}
			if err := m.equivariance(); err != nil {
				t.Fatal(err)
			}
			labeled, shortest := m.bfs(false)
			orbits, slots := m.bfs(true)
			t.Logf("n=%d broken=%t labeled=%d orbits=%d", m.n, broken, len(labeled), len(orbits))
			projected := make(map[symState]struct{}, len(orbits))
			for s := range labeled {
				slices.Sort(s[:m.n])
				projected[s] = struct{}{}
			}
			if !maps.Equal(projected, orbits) {
				t.Fatal("reachable orbits differ from the labeled projection")
			}
			if !broken {
				if len(labeled) != tc.labeled || len(orbits) != tc.orbits || shortest != nil || slots != nil {
					t.Fatalf("unexpected delivery product or violation: labeled=%v reduced=%v", shortest, slots)
				}
				continue
			}
			if len(shortest) != 3 || len(slots) != len(shortest) {
				t.Fatalf("shortest violation: labeled=%v reduced=%v", shortest, slots)
			}
			path := m.lift(slots)
			t.Logf("shortest=%d slots=%v concrete=%v", len(shortest), slots, path)
			// Replay from scratch in the labeled systems, without sorting.
			bad, good, raw := m.initial, m.initial, m.initial
			for i, a := range path {
				bad = m.step(bad, a)
				good = symDelivery(good, a)
				raw = m.step(raw, slots[i])
				if bad.safe() != (i+1 < len(path)) || !good.safe() {
					t.Fatalf("wrong replay at %v: broken=%v original=%v", path[:i+1], bad, good)
				}
			}
			if m.n > 1 && !raw.safe() {
				t.Fatal("slot numbers replayed as actor IDs; trace did not require relabeling")
			}
		}
	}
}
