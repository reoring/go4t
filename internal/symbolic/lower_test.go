package symbolic

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func lowerStep(t *testing.T, m *Model, s []int64, name string) []int64 {
	t.Helper()
	e := slices.Index(m.Events, name)
	if e < 0 || m.Permit[e].Value(s) != 1 {
		t.Fatalf("unexpected refusal of %s on %v", name, s)
	}
	next := make([]int64, len(m.Fields))
	for i, x := range m.Next[e] {
		next[i] = x.Value(s)
	}
	return next
}

func TestLowerOrderedUpdates(t *testing.T) {
	const source = `package exchange
type Mode = Paused | Working | Done deriving Eq, Ord
type State = Frame{mode: Mode, left: Int, right: Int, enabled: Bool}
type Event = None | Add | Some
alias Snapshot = State
let offset: Int = -3
func initial() Snapshot {
  Frame{right: offset, enabled: true, left: 9223372036854775807 + 1, mode: Working}
}
func _swap(s State) State {
  let Frame{left: n, ..} = s
  func previous() Int { n }
  let n = s.right
  s{right: previous(), left: n, mode: Paused}
}
func step(cur Snapshot, e Event) State {
  let q = cur{enabled: false}
  match e {
    Some | None if cur.enabled => _swap(q)
    Some if cur.mode == Paused => q{left: -q.left, enabled: true}
    Some => q{left: -1}
    Add => q{left: offset * q.right - q.left, right: q.left}
    _ => q
  }
}
func head(s Snapshot) Bool { s.mode > Paused && s.left < s.right }
func legal(s State, e Event) Bool {
  match s.enabled { true => true; false => match e { Some => true; _ => false } }
}
func active(s State) Bool {
  match s.mode { Paused | Working if s.left != 0 => s.enabled; _ => false }
}
func unselected(s State) Bool { unselected(s) }
`
	m, err := load(context.Background(), Request{Files: map[string][]byte{"exchange.gt": []byte(source)},
		Target: "head", Allowed: "legal", Predicates: []string{"active"}})
	if err != nil {
		t.Fatal(err)
	}
	if m.Constructor != "Frame" || !slices.Equal(m.Events, []string{"None", "Add", "Some"}) ||
		!slices.Equal(m.Initial, []int64{1, math.MinInt64, -3, 1}) || m.Safe.Value(m.Initial) != 1 || m.Hints[0].Value(m.Initial) != 1 {
		t.Fatalf("wrong resolved start: %s %v %v", m.Constructor, m.Events, m.Initial)
	}
	for _, event := range []string{"Some", "None"} {
		s := lowerStep(t, m, m.Initial, event)
		if !slices.Equal(s, []int64{0, -3, math.MinInt64, 0}) || m.Safe.Value(s) != 0 || m.Hints[0].Value(s) != 0 || m.Permit[0].Value(s) != 0 {
			t.Fatalf("%s swap: %v", event, s)
		}
		if got := lowerStep(t, m, s, "Some"); !slices.Equal(got, []int64{0, 3, math.MinInt64, 1}) {
			t.Fatalf("guard fallthrough: %v", got)
		}
	}
	if got := lowerStep(t, m, m.Initial, "Add"); !slices.Equal(got, []int64{1, math.MinInt64 + 9, math.MinInt64, 0}) {
		t.Fatalf("simultaneous wrapping assignments: %v", got)
	}
}

func TestLowerWideRecord(t *testing.T) {
	var fields, values []string
	for i := range 103 {
		fields = append(fields, fmt.Sprintf("b%d: Bool", i))
		values = append(values, fmt.Sprint(i == 102))
	}
	src := `package wide
type State = {` + strings.Join(fields, ", ") + `}
type Event = Swap
func initial() State { State(` + strings.Join(values, ", ") + `) }
func step(s State, e Event) State { s{b102: s.b38, b38: s.b102} }
func safe(s State) Bool { s.b38 != s.b102 }
`
	m, err := load(context.Background(), Request{Files: map[string][]byte{"wide.gt": []byte(src)}, Target: "safe"})
	if err != nil {
		t.Fatal(err)
	}
	next := lowerStep(t, m, m.Initial, "Swap")
	if next[38] != 1 || next[102] != 0 || m.Safe.Value(next) != 1 {
		t.Fatalf("lost a field across the word boundary: %v", next)
	}
}

func TestLowerDetailControls(t *testing.T) {
	for _, tc := range []struct {
		path, fault, events string
		want                []int64
	}{
		{"symbolic/reservation/model.gt", "", "Issue Advance Deliver", []int64{1, 1, 0, 0, 0}},
		{"induction/delivery.gt", "", "Send Fence Arrive", []int64{1, 0, 0, 0}},
		{"abstraction/cegar/model.gt", "false", "Issue Zero One Revoke Deliver One", []int64{0, 3}},
		{"abstraction/generation/model.gt", "false", "Issue Advance Deliver", []int64{1, 0, 0, 0, 0}},
		{"symbolic/controller/model.gt", "Correct", "Observe Dispatch Arrive LoseReply Restart Retry Advance Arrive", []int64{7, 0, 1, 0, 0, 0, 0, 0, 1}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "cmd", "go4t", "testdata", tc.path))
			if err != nil {
				t.Fatal(err)
			}
			src := string(data)
			if tc.fault != "" {
				src = strings.ReplaceAll(src, "step(", "detail(") + "\nfunc step(s State, e Event) State { detail(s, e, " + tc.fault + ") }\n"
			}
			if tc.path == "abstraction/generation/model.gt" {
				src = strings.ReplaceAll(src, "initial(", "startAt(") + "\nfunc initial() State { startAt(0) }\n"
			}
			m, err := load(context.Background(), Request{Files: map[string][]byte{"model.gt": []byte(src)}, Target: "safe"})
			if err != nil {
				t.Fatal(err)
			}
			s := m.Initial
			for _, name := range strings.Fields(tc.events) {
				s = lowerStep(t, m, s, name)
			}
			if !slices.Equal(s, tc.want) || m.Safe.Value(s) != 1 {
				t.Fatalf("after %s got %v, want safe %v", tc.events, s, tc.want)
			}
		})
	}
}
