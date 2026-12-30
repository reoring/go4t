package replay_test

import (
	"sync"
	"testing"

	"github.com/reoring/go4t/replay"
	"github.com/reoring/go4t/verify/linear"
)

func TestRecorderSnapshots(t *testing.T) {
	var r replay.Recorder[string, int]
	first := r.Invoke(7, "inc")
	second := r.Invoke(7, "read")
	if err := r.Return(second, 0); err != nil {
		t.Fatal(err)
	}
	before := r.History()
	if err := r.Return(first, 1); err != nil {
		t.Fatal(err)
	}
	if len(before) != 2 || before[0].ID != first || before[0].Return != nil || before[0].Output != nil ||
		before[1].ID != second || before[1].Return == nil || *before[1].Return != 3 || before[1].Output == nil || *before[1].Output != 0 {
		t.Fatalf("expected one pending call and one observed zero: %+v", before)
	}
	other := r.History()
	before[1].Input = "changed"
	*before[1].Return, *before[1].Output = 99, 99
	for _, h := range [][]linear.Call[string, int]{other, r.History()} {
		if len(h) != 2 || h[0].Client != 7 || h[0].Input != "inc" || h[0].Invoke != 1 ||
			h[0].Return == nil || *h[0].Return != 4 || h[0].Output == nil || *h[0].Output != 1 ||
			h[1].Client != 7 || h[1].Input != "read" || h[1].Invoke != 2 ||
			h[1].Return == nil || *h[1].Return != 3 || h[1].Output == nil || *h[1].Output != 0 {
			t.Fatalf("snapshot changed another history: %+v", h)
		}
	}
}

func TestRecorderInvalidReturns(t *testing.T) {
	var r replay.Recorder[string, int]
	id := r.Invoke(0, "read")
	for _, bad := range []uint64{0, id + 1, ^uint64(0)} {
		if err := r.Return(bad, 1); err == nil {
			t.Fatalf("accepted unknown ID %d", bad)
		}
	}
	if err := r.Return(id, 2); err != nil {
		t.Fatal(err)
	}
	if err := r.Return(id, 3); err == nil {
		t.Fatal("accepted second reply")
	}
	r.Invoke(0, "inc")
	h := r.History()
	if len(h) != 2 || h[0].Return == nil || *h[0].Return != 2 || h[0].Output == nil || *h[0].Output != 2 || h[1].Invoke != 3 {
		t.Fatalf("rejected replies changed the history: %+v", h)
	}
}

func TestRecorderConcurrent(t *testing.T) {
	const n = 16
	var r replay.Recorder[int, int]
	var invoked, done sync.WaitGroup
	invoked.Add(n)
	done.Add(n)
	resume := make(chan struct{})
	for i := range n {
		go func() {
			defer done.Done()
			id := r.Invoke(0, i)
			invoked.Done()
			<-resume
			if err := r.Return(id, i+1); err != nil {
				t.Error(err)
			}
		}()
	}
	invoked.Wait()
	pending := r.History()
	close(resume)
	during := r.History()
	done.Wait()
	final := r.History()
	if len(pending) != n || len(during) != n || len(final) != n {
		t.Fatalf("lost calls: %d pending, %d during, %d final", len(pending), len(during), len(final))
	}
	ids, returns := map[uint64]bool{}, map[uint64]bool{}
	for i, c := range final {
		if c.ID == 0 || ids[c.ID] || c.Invoke != uint64(i+1) || pending[i].ID != c.ID || pending[i].Return != nil || pending[i].Output != nil {
			t.Fatalf("invalid pending call: %+v, final %+v", pending[i], c)
		}
		if c.Return == nil || *c.Return <= n || *c.Return > 2*n || returns[*c.Return] || c.Output == nil || *c.Output != c.Input+1 {
			t.Fatalf("invalid completion: %+v", c)
		}
		ids[c.ID], returns[*c.Return] = true, true
		d := during[i]
		if d.ID != c.ID || (d.Return == nil) != (d.Output == nil) || d.Return != nil && (*d.Return != *c.Return || *d.Output != *c.Output) {
			t.Fatalf("inconsistent concurrent snapshot: %+v, final %+v", d, c)
		}
	}
}
