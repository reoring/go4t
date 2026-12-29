//go:build conformancepoc

package workflow

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	poc "github.com/reoring/go4t/cmd/go4t/testdata/conformance"
	"github.com/reoring/go4t/replay"
)

// This is the receiver boundary only. The owner is pre-protected and
// deletion is a fixture input, not a simulated Kubernetes write. A Close
// commits synchronously; the intermediate Closing receipt is not observable.
type storeAdapter struct {
	t        *testing.T
	fixture  *fixture
	store    *Store
	pending  *Grant
	rejected bool
}

type storeView struct {
	state                    State
	bound, pending, rejected bool
}

var _ replay.Adapter[storeView] = (*storeAdapter)(nil)

func (a *storeAdapter) Reset(context.Context) error {
	a.fixture = newFixture(a.t)
	a.store = a.fixture.open(a.t)
	a.pending = nil
	a.rejected = false
	return nil
}

func (a *storeAdapter) Apply(ctx context.Context, cmd string) error {
	a.rejected = false
	key := a.fixture.g.Key
	switch cmd {
	case "issue":
		return a.store.Authorize(ctx, a.fixture.g)
	case "queue":
		g, err := a.store.Current(ctx, key)
		if err != nil {
			return err
		}
		a.pending = &g
	case "deliver":
		if a.pending == nil {
			return errors.New("no queued request")
		}
		err := a.store.Apply(ctx, *a.pending)
		a.pending = nil
		if errors.Is(err, ErrClosed) {
			a.rejected = true
			return nil
		}
		return err
	case "close":
		return a.store.Close(ctx, key)
	case "restart":
		a.store = a.fixture.open(a.t)
	default:
		return fmt.Errorf("unknown receiver command: %q", cmd)
	}
	return nil
}

func (a *storeAdapter) Observe(ctx context.Context) (storeView, error) {
	key := a.fixture.g.Key
	s, err := a.store.Observe(ctx, key)
	if err != nil {
		return storeView{}, err
	}
	reg, found, err := a.store.Lookup(ctx, key)
	if found && reg.Grant != a.fixture.g {
		return storeView{}, errors.New("wrong durable grant")
	}
	return storeView{s, found, a.pending != nil, a.rejected}, err
}

func TestReceiverConformance(t *testing.T) {
	r := poc.LoadFinalizer(t, "../..")
	type command struct {
		label     string
		expansion []string
	}
	commands := func(s poc.State) []command {
		out := []command{{"restart", []string{"Restart"}}}
		if s.Owner == "Protected" {
			out = append(out, command{"delete-fixture", []string{"Delete"}})
			if s.Receipt == "Absent" {
				out = append(out, command{"issue", []string{"Authorize"}})
			}
			if s.Receipt == "Granted" && !s.Applying {
				out = append(out, command{"queue", []string{"Observe", "Submit"}})
			}
		}
		if s.Owner == "Deleting" && s.Receipt != "Closed" {
			out = append(out, command{"close", []string{"Observe", "Submit", "DeliverClose", "FinishClose"}})
		}
		if s.Applying {
			out = append(out, command{"deliver", []string{"DeliverApply"}})
		}
		return out
	}
	type transition struct {
		state int
		event string
	}
	advance := func(id int, events []string) int {
		for _, e := range events {
			id = r.Next[id][slices.Index(r.Events, e)]
		}
		return id
	}
	project := func(s poc.State, rejected bool) storeView {
		state, ok := map[string]State{"Absent": Absent, "Granted": Granted, "Applied": Applied, "Closed": Closed}[s.Receipt]
		if !ok {
			t.Fatalf("no stable observation for %s", s.Receipt)
		}
		return storeView{state, s.Receipt == "Applied", s.Applying, rejected}
	}
	// Compute the entire plan without executing the implementation. The
	// prefix to each command is only a test seed, not a fixture snapshot.
	initial := advance(0, []string{"Observe", "Submit"})
	queue := []int{initial}
	prefix := map[int][]command{initial: nil}
	var suite [][]command
	for head := 0; head < len(queue); head++ {
		id := queue[head]
		for _, cmd := range commands(r.States[id]) {
			path := append(slices.Clone(prefix[id]), cmd)
			next := advance(id, cmd.expansion)
			if _, known := prefix[next]; !known {
				prefix[next] = path
				queue = append(queue, next)
			}
			if cmd.label != "delete-fixture" {
				suite = append(suite, path)
			}
		}
	}
	var adapter replay.Adapter[storeView] = &storeAdapter{t: t}
	covered := map[transition]bool{}
	ctx := t.Context()
	rejections := 0
	for _, path := range suite {
		if err := adapter.Reset(ctx); err != nil {
			t.Fatal(err)
		}
		id := initial
		if got, err := adapter.Observe(ctx); err != nil || got != project(r.States[id], false) {
			t.Fatalf("initial: %+v %v", got, err)
		}
		for _, cmd := range path {
			next := advance(id, cmd.expansion)
			if cmd.label != "delete-fixture" {
				rejected := cmd.label == "deliver" && r.States[id].Receipt == "Closed"
				want := project(r.States[next], rejected)
				if err := adapter.Apply(ctx, cmd.label); err != nil {
					t.Fatalf("%v: %v", path, err)
				}
				for range 2 {
					if got, err := adapter.Observe(ctx); err != nil || got != want {
						t.Fatalf("%v: %s got %+v, want %+v: %v", path, cmd.label, got, want, err)
					}
				}
				if rejected {
					rejections++
				}
				covered[transition{id, cmd.label}] = true
			}
			id = next
		}
	}
	if len(covered) != len(suite) || rejections == 0 {
		t.Fatalf("incomplete grouped coverage: %d/%d, late rejections %d", len(covered), len(suite), rejections)
	}
	t.Logf("receiver: %d grouped boundary states; %d/%d executable commands matched; %d late rejections; separate full model denominator %d", len(queue), len(covered), len(suite), rejections, len(r.States)*len(r.Events))
}
