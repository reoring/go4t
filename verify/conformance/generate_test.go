package conformance

import (
	"context"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/reoring/go4t/verify"
)

var generationID = Identity{Name: "Test", Subject: strings.Repeat("a", 64), Tool: "test-v1"}

// Z and A tie for first discovery of state 1. State 2 is a dead end.
func generationModel() Model[int] {
	return Model[int]{
		Events:  []string{"Z", "A", "Wait", "Disabled"},
		Allowed: func(s, e int) bool { return s == 0 && e < 3 || s == 1 && (e == 0 || e == 2) },
		Step: func(s, e int) int {
			if e == 2 {
				return s
			}
			return s + 1
		},
		Observe: func(s int) Fields { return Fields{"level": strconv.Itoa(s)} },
	}
}

func TestGenerateCoverSnapshots(t *testing.T) {
	m := generationModel()
	fields := Fields{}
	marks := []Mark{{Kind: Read, Name: "Get"}, {Kind: Effect, Name: "Write"}}
	var cost uint64
	m.Observe = func(s int) Fields {
		fields["level"] = strconv.Itoa(s)
		return fields
	}
	m.Checkpoints = func(s, e, next int) ([]Mark, *uint64) {
		marks[1].Target = m.Events[e]
		cost = uint64(s + e)
		return marks, &cost
	}
	r := Generate(context.Background(), m, generationID, Limits{States: 3, Edges: 5, Depth: 2, Steps: 6})
	if r.Verdict != verify.Exhaustive {
		t.Fatal(r)
	}
	s := r.Suite
	fields["level"], marks[1].Target, cost, m.Events[0] = "changed", "changed", 42, "changed"
	want := [][]string{{"A"}, {"Wait"}, {"Z", "Wait"}, {"Z", "Z"}}
	if !reflect.DeepEqual(s.Paths, want) || s.Counts != (Counts{States: 3, Transitions: 5, SelfLoops: 2, Traces: 4, Steps: 6}) {
		t.Fatalf("paths=%v counts=%+v", s.Paths, s.Counts)
	}
	edge := s.Rows[0].Edges[0]
	if s.Rows[0].State["level"] != "0" || edge.Marks[0].Kind != Read || edge.Marks[1].Target != "Z" || edge.Cost == nil || *edge.Cost != 0 {
		t.Fatalf("lost snapshots: %+v", s.Rows[0])
	}
	if err := s.Validate(s.Digest); err != nil {
		t.Fatal(err)
	}
}

func TestGenerateAtDepthZero(t *testing.T) {
	m := generationModel()
	m.Allowed = func(int, int) bool { return false }
	m.Step = func(int, int) int {
		t.Fatal("disabled step")
		return 0
	}
	r := Generate(context.Background(), m, generationID, Limits{})
	if r.Verdict != verify.Exhaustive || !reflect.DeepEqual(r.Suite.Paths, [][]string{{}}) || r.Suite.Counts != (Counts{States: 1, Traces: 1}) || r.Suite.Validate(r.Suite.Digest) != nil {
		t.Fatalf("missing reset: %+v", r)
	}
	m.Allowed = func(_, e int) bool { return e == 2 }
	m.Step = func(s, e int) int { return s }
	r = Generate(context.Background(), m, generationID, Limits{})
	if r.Verdict != verify.Exhaustive || !reflect.DeepEqual(r.Suite.Paths, [][]string{{"Wait"}}) {
		t.Fatalf("missing frontier loop: %+v", r)
	}
}

func TestGenerateCuts(t *testing.T) {
	for _, limits := range []Limits{{Depth: 1}, {Depth: -1, States: 2}, {Depth: -1, Edges: 4}, {Depth: -1, Steps: 5}} {
		r := Generate(context.Background(), generationModel(), generationID, limits)
		if r.Verdict != verify.Bounded || r.Suite != nil {
			t.Fatalf("%+v: %+v", limits, r)
		}
	}
	m := generationModel()
	m.Events, m.Allowed = []string{"Tick"}, nil
	m.Step = func(s, _ int) int {
		if s >= 3 {
			t.Fatal("kept exploring an open chain past the step budget")
		}
		return s + 1
	}
	if r := Generate(context.Background(), m, generationID, Limits{Depth: -1, Steps: 3}); r.Verdict != verify.Bounded || r.Suite != nil {
		t.Fatal(r)
	}
}

func TestGenerateReplayMustAgree(t *testing.T) {
	for _, change := range []string{"identity", "projection", "mark", "lower cost", "cancel"} {
		t.Run(change, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			// Only one terminal path. Perturb its intermediate state on
			// replay even though the final projection would be unchanged.
			m := generationModel()
			m.Events = []string{"Z"}
			replay := false
			m.Step = func(s, _ int) int {
				if s == 0 && replay && change == "identity" {
					return 2
				}
				return s + 1
			}
			m.Observe = func(s int) Fields {
				if s == 2 {
					if replay && change == "cancel" {
						cancel()
					}
					replay = true
				}
				return Fields{"changed": strconv.FormatBool(replay && s == 1 && change == "projection")}
			}
			m.Checkpoints = func(s, _, _ int) ([]Mark, *uint64) {
				cost := uint64(2)
				if replay && s == 0 && change == "lower cost" {
					cost--
				}
				if replay && s == 0 && change == "mark" {
					return []Mark{{Kind: Effect, Name: "extra"}}, &cost
				}
				return nil, &cost
			}
			want := verify.Unknown
			if change == "cancel" {
				want = verify.Bounded
			}
			if r := Generate(ctx, m, generationID, Limits{Depth: -1}); r.Verdict != want || r.Suite != nil {
				t.Fatal(r)
			}
		})
	}
}
