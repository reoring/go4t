package machinesynth

import (
	"bytes"
	"context"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/format"
)

func TestInteractiveApproval(t *testing.T) {
	source, err := os.ReadFile("../../controller/example/policies/publication-open/requirements.gt")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	q := Question{State: "Live", Event: "Revoke", Candidates: 3, Options: []Option{{"Waiting", 1}, {"Approved", 1}, {"Live", 1}}}
	pending, err := Interact(ctx, source, nil, nil)
	if err != nil || pending.Outcome != "UNDERSPECIFIED" || pending.Machine != nil || pending.Requirements != nil || !reflect.DeepEqual(pending.Pending, &q) {
		t.Fatalf("unexpected open question: %+v %v", pending, err)
	}
	for _, option := range q.Options {
		t.Run(option.Next, func(t *testing.T) {
			r, err := Interact(ctx, source, []Answer{{q.State, q.Event, option.Next}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if r.Pending != nil || r.Outcome != "SYNTHESIZED" || r.Machine == nil || r.Machine.Search.Solutions != 1 || r.History == nil || r.History.Edges != 9 || !bytes.HasPrefix(r.Requirements, source) || !reflect.DeepEqual(r.Decisions, []Decision{{q, option.Next, 1}}) {
				t.Fatalf("incomplete decision: %+v", r)
			}
			if got := indexRows(r.Machine.IR)[stepKey{"Live", "Revoke"}]; got != option.Next {
				t.Fatalf("got %s, want %s", got, option.Next)
			}
			formatted, err := format.Source(r.Requirements)
			if err != nil {
				t.Fatal(err)
			}
			replayed, err := Synthesize(ctx, string(formatted))
			if err != nil || !reflect.DeepEqual(replayed.IR, r.Machine.IR) || !bytes.Equal(replayed.Source, r.Machine.Source) {
				t.Fatalf("formatted requirements did not replay: %v", err)
			}
		})
	}
}

func TestInteractiveAlreadyUnique(t *testing.T) {
	src := []byte(fixture(t, "configmap.gt"))
	result, err := Interact(context.Background(), src, nil, func(Question) (string, error) { t.Fatal("prompted for a unique model"); return "", nil })
	if err != nil || len(result.Decisions) != 0 || result.Machine == nil || result.Search.Solutions != 1 || !bytes.Equal(result.Requirements, src) || result.InputSHA256 != result.RequirementsSHA256 {
		t.Fatalf("unique model: %+v %v", result, err)
	}
}

// Deliberately construct tables independently of the base-S ID reader.
// Of the 16 tables, exactly four never leave Cold. At each node verify the
// minimax question against the remaining concrete rows and visit every answer.
func TestInteractiveAllPaths(t *testing.T) {
	ctx := context.Background()
	o := &oracle{domains: domains{States: []string{"Cold", "Warm"}, Events: []string{"Sync", "Flip"}}}
	var tables [][4]int
	var ids []uint32
	for a := range 2 {
		for b := range 2 {
			for c := range 2 {
				for d := range 2 {
					if a == 0 && b == 0 {
						continue
					}
					tables = append(tables, [4]int{a, b, c, d})
					ids = append(ids, uint32(a+2*b+4*c+8*d))
				}
			}
		}
	}
	leaves := make(map[[4]int]bool)
	depths := make(map[int]int)
	var visit func([]Answer, [][4]int)
	visit = func(path []Answer, subset [][4]int) {
		trace := &Interaction{}
		got, err := o.resolve(ctx, slices.Clone(ids), path, nil, trace)
		if err != nil {
			t.Fatal(path, err)
		}
		if len(subset) == 1 {
			if trace.Pending != nil || !slices.Equal(got.Next, subset[0][:]) || leaves[subset[0]] {
				t.Fatal("wrong leaf", path, got, subset)
			}
			leaves[subset[0]] = true
			depths[len(path)]++
			return
		}
		q := trace.Pending
		if q == nil || got.Next != nil || q.Candidates != len(subset) {
			t.Fatal("missing question", path, trace)
		}
		best, worst := -1, len(subset)
		for i := range 4 {
			zeros := 0
			for _, row := range subset {
				if row[i] == 0 {
					zeros++
				}
			}
			if n := max(zeros, len(subset)-zeros); n < worst {
				best, worst = i, n
			}
		}
		if q.State != o.States[best/2] || q.Event != o.Events[best%2] || len(q.Options) != 2 {
			t.Fatalf("non-minimax question at %v: %+v", path, q)
		}
		for i, opt := range q.Options {
			var branch [][4]int
			for _, row := range subset {
				if row[best] == i {
					branch = append(branch, row)
				}
			}
			if opt.Next != o.States[i] || opt.Remaining != len(branch) {
				t.Fatal("incorrect option", path, opt, branch)
			}
			visit(append(path, Answer{q.State, q.Event, opt.Next}), branch)
		}
	}
	visit(nil, tables)
	if len(leaves) != 12 || depths[3] != 4 || depths[4] != 8 {
		t.Fatalf("leaf counts: %d, depths=%v", len(leaves), depths)
	}
	t.Logf("all %d tables recovered; questions per path: %v", len(leaves), depths)
}

func TestInteractiveAnswerScope(t *testing.T) {
	// Only IDs 1 and 2 survive: row zero may select B or C, never A.
	o := &oracle{domains: domains{States: []string{"A", "B", "C"}, Events: []string{"Tick"}}}
	resolve := func(answers []Answer, ask func(Question) (string, error)) (implementation, error) {
		return o.resolve(context.Background(), []uint32{1, 2}, answers, ask, &Interaction{})
	}
	for _, answers := range [][]Answer{
		{{"A", "Tick", "A"}}, {{"A", "Tick", "D"}}, {{"B", "Tick", "C"}}, {{"A", "Tock", "B"}}, {{"A", "Tick", "B"}, {"B", "Tick", "A"}},
	} {
		if got, err := resolve(answers, nil); got.Next != nil || err == nil || !strings.Contains(err.Error(), "INVALID") {
			t.Fatalf("accepted %v: %+v %v", answers, got, err)
		}
	}
	got, err := resolve(nil, func(q Question) (string, error) {
		if !slices.Equal(q.Options, []Option{{"B", 1}, {"C", 1}}) {
			t.Fatalf("infeasible choices: %+v", q)
		}
		return "C", nil
	})
	if err != nil || !slices.Equal(got.Next, []int{2, 0, 0}) {
		t.Fatal(got, err)
	}
	if got, err := resolve(nil, func(Question) (string, error) { return "", context.Canceled }); got.Next != nil || !errors.Is(err, context.Canceled) {
		t.Fatal(got, err)
	}
}
