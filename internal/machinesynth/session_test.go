package machinesynth

import (
	"context"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func openPublication(t testing.TB) []byte {
	t.Helper()
	open, err := os.ReadFile("../../controller/example/policies/publication-open/requirements.gt")
	if err != nil {
		t.Fatal(err)
	}
	return open
}

func TestIncrementalPublication(t *testing.T) {
	open := openPublication(t)
	ctx := context.Background()
	var s Session
	var prev string
	update := func(source, reason, outcome string) *Revision {
		t.Helper()
		r, err := s.Update(ctx, []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		if r.PreviousSHA256 != prev || r.Outcome != outcome || r.Reuse.Reason != reason || r.Reuse.Rechecked+r.Reuse.Reused != 19683 || r.Search.Tables != 19683 || r.Search.ReachPass != 17442 {
			t.Fatalf("unexpected revision: %+v", r)
		}
		prev = r.InputSHA256
		if reason != "cold" && (r.Reuse.Mode != "INCREMENTAL" || r.Reuse.Rechecked != 0) {
			t.Fatalf("unnecessary graph checks: %+v", r.Reuse)
		}
		if outcome != "SYNTHESIZED" && (r.Machine != nil || r.History != nil) {
			t.Fatal("stale output after", outcome)
		}
		t.Log(outcome, r.Search, r.Reuse)
		return r
	}
	first := update(string(open), "cold", "UNDERSPECIFIED")
	if first.Question == nil || first.Question.Candidates != 3 || first.Reuse.Rechecked != 19683 {
		t.Fatal(first)
	}
	const decision = "//go4t:transition Live Revoke "
	for _, next := range []string{"Live", "Waiting", "Approved"} {
		source := string(open) + decision + next + "\n"
		r := update(source, "transitions", "SYNTHESIZED")
		full, err := Synthesize(ctx, source)
		if err != nil || !reflect.DeepEqual(full, r.Machine) || r.History.Edges != 9 || indexRows(r.Machine.IR)[stepKey{"Live", "Revoke"}] != next {
			t.Fatalf("full comparison %s: %+v %v", next, r, err)
		}
		// A consumer must not be able to corrupt a later lookup through a
		// previously returned IR or proof byte slice.
		r.Machine.IR.Types.State[0] = "corrupted"
		r.Machine.IR.Types.Event[0] = "corrupted"
		r.Machine.Source[0] = '!'
	}
	bad := string(open) + "//go4t:transition Waiting Publish Live\n"
	conflict := update(bad, "transitions", "CONFLICT")
	if conflict.Search.Solutions != 0 || conflict.Question != nil {
		t.Fatal(conflict)
	}
	if r, err := s.Update(ctx, []byte("invalid")); err == nil || r != nil {
		t.Fatal(r, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if r, err := s.Update(cancelled, open); r != nil || !errors.Is(err, context.Canceled) {
		t.Fatal(r, err)
	}
	restored := update(string(open), "transitions", "UNDERSPECIFIED")
	if !reflect.DeepEqual(first.Question, restored.Question) {
		t.Fatalf("retraction lost answers: %+v", restored.Question)
	}
	comment := update(string(open)+"// no change to any observation\n", "unchanged-observations", "UNDERSPECIFIED")
	if comment.InputSHA256 == restored.InputSHA256 || !reflect.DeepEqual(comment.Question, first.Question) {
		t.Fatal(comment)
	}
}

func TestIncrementalChangedEdge(t *testing.T) {
	// Only Live/Revoke with a prior receipt and a destination of Waiting
	// changes. A receipt update can change all later observations.
	open := openPublication(t)
	changed := strings.Replace(string(open), "(s == Live && next != Waiting)", "s == Live", 1)
	ctx := context.Background()
	var session Session
	for i, source := range []string{string(open), changed, string(open)} {
		r, err := session.Update(ctx, []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		full, err := Interact(ctx, []byte(source), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if full.Search != r.Search || !reflect.DeepEqual(full.Pending, r.Question) || r.Outcome != "UNDERSPECIFIED" {
			t.Fatalf("different answers: %+v %+v", r, full)
		}
		if i > 0 && (r.Reuse.Reused == 0 || r.Reuse.Rechecked == 0 || r.Reuse.Reused+r.Reuse.Rechecked != r.Search.Tables) {
			t.Fatalf("no selective invalidation: %+v", r.Reuse)
		}
		if i == 1 && (r.Search.Solutions != 2 || !slices.Equal(r.Question.Options, []Option{{"Approved", 1}, {"Live", 1}})) {
			t.Fatal(r.Question)
		}
		t.Logf("revision %d: %+v %+v", i, r.Search, r.Reuse)
	}
}

func TestIncrementalFootprintCapacity(t *testing.T) {
	// A larger table budget must not silently truncate the dependency masks.
	var f footprint
	for states := 1; ; states++ {
		if _, err := tableCount(states, 1); err != nil {
			break
		}
		f.states = 1 << (states - 1)
		f.products = 1 << (2*states - 1)
		if f.states == 0 || f.products == 0 {
			t.Fatalf("footprint too small for %d states", states)
		}
	}
}

// Isolate graph selection work from driver builds, proof checking and I/O.
func BenchmarkRevisionSearch(b *testing.B) {
	ctx := context.Background()
	o, err := loadOracle(ctx, string(openPublication(b)))
	if err != nil {
		b.Fatal(err)
	}
	baseline, _, _, _, err := scanRevision(ctx, nil, o)
	if err != nil {
		b.Fatal(err)
	}
	next := *o
	next.transitions = []int{-1, -1, -1, -1, -1, -1, -1, -1, 2}
	for _, incremental := range []bool{false, true} {
		name := "full"
		if incremental {
			name = "incremental"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				if incremental {
					_, counts, _, _, err := scanRevision(ctx, baseline, &next)
					if err != nil || counts.Solutions != 1 {
						b.Fatal(counts, err)
					}
				} else {
					_, counts, err := solve(ctx, &next)
					if err != nil || counts.Solutions != 1 {
						b.Fatal(counts, err)
					}
				}
			}
		})
	}
}
