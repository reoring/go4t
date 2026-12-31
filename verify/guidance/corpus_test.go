package guidance_test

import (
	"errors"
	"math"
	"reflect"
	"testing"

	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/guidance"
)

func witness(value uint64) decision.Witness {
	return decision.Witness{Subject: "queue", Protocol: "v1", Choices: []decision.Choice{
		{Site: "actor", Kind: "choice", Options: []string{"send", "receive"}, Value: 1},
		{Site: "payload", Kind: "bits", Width: 64, Value: value},
	}}
}

func TestCorpusWatermarksAndRotation(t *testing.T) {
	open := guidance.Feedback{Sites: []string{"open", "open"}}
	for _, limit := range []int{-1, 0} {
		c := guidance.NewCorpus("queue", "v1", limit)
		if ok, err := c.Offer(guidance.Example{Witness: witness(0), Feedback: open}); ok || err == nil {
			t.Fatalf("retained input with limit %d", limit)
		}
	}
	c := guidance.NewCorpus("queue", "v1", 2)
	if _, ok := c.Next(); ok {
		t.Fatal("empty corpus returned a parent")
	}
	offer := func(value uint64, f guidance.Feedback, want bool) {
		t.Helper()
		if got, err := c.Offer(guidance.Example{Witness: witness(value), Feedback: f}); got != want || err != nil {
			t.Fatalf("offer %d: improved=%t, want %t: %v", value, got, want, err)
		}
	}
	high := func(n int64) guidance.Feedback { return guidance.Feedback{Max: map[string]int64{"depth": n}} }
	low := func(n int64) guidance.Feedback { return guidance.Feedback{Min: map[string]int64{"depth": n}} }
	offer(0, guidance.Feedback{}, false)
	offer(1, open, true)
	offer(2, high(math.MinInt64), true)
	offer(3, low(math.MaxInt64), true)
	offer(4, high(math.MaxInt64), true)
	offer(5, low(math.MinInt64), true)
	offer(6, high(math.MaxInt64), false)
	offer(7, low(math.MinInt64), false)
	offer(8, high(0), false)
	offer(9, low(0), false)
	offer(1, open, false) // Eviction cannot turn an old hit into a new one.
	next := func(values ...uint64) {
		t.Helper()
		for _, value := range values {
			w, ok := c.Next()
			if !ok || !reflect.DeepEqual(w, witness(value)) {
				t.Fatalf("expected parent %d, got %+v", value, w)
			}
			w.Choices[0].Options[0] = "changed"
		}
	}
	next(4, 5, 4)
	offer(10, guidance.Feedback{Sites: []string{"close"}}, true)
	next(5, 10, 5)
	offer(11, guidance.Feedback{Max: map[string]int64{"cost": -1}}, true)
	entries := c.Entries()
	if len(entries) != 2 || !reflect.DeepEqual(entries[0].Witness, witness(10)) || !reflect.DeepEqual(entries[1].Witness, witness(11)) {
		t.Fatalf("wrong FIFO retention: %+v", entries)
	}
	next(10, 11)
	offer(12, high(1), false) // The watermark survives eviction too.
}

func TestCorpusRejectsInvalidObservationsAtomically(t *testing.T) {
	c := guidance.NewCorpus("queue", "v1", 1)
	hit := guidance.Feedback{Sites: []string{"sent"}}
	for _, change := range []func(*decision.Witness){
		func(w *decision.Witness) { w.Subject = "other" },
		func(w *decision.Witness) { w.Protocol = "v2" },
		func(w *decision.Witness) { w.Choices = nil },
		func(w *decision.Witness) { w.Choices[0].Value = 2 },
		func(w *decision.Witness) { w.Choices[0].Options = nil },
		func(w *decision.Witness) { w.Choices[0].Options[1] = "send" },
		func(w *decision.Witness) { w.Choices[1].Options = []string{"unexpected"} },
	} {
		w := witness(0)
		change(&w)
		if ok, err := c.Offer(guidance.Example{Witness: w, Feedback: hit}); ok || !errors.Is(err, decision.ErrDrift) {
			t.Fatalf("accepted invalid input: %+v, %v", w, err)
		}
		if err := c.Pin("regression", w); !errors.Is(err, decision.ErrDrift) {
			t.Fatalf("pinned invalid input: %+v, %v", w, err)
		}
	}
	for _, f := range []guidance.Feedback{
		{Sites: []string{"sent", " "}},
		{Sites: hit.Sites, Max: map[string]int64{"": 1}},
		{Sites: hit.Sites, Min: map[string]int64{"\t": 1}},
	} {
		if ok, err := c.Offer(guidance.Example{Witness: witness(0), Feedback: f}); ok || err == nil {
			t.Fatalf("accepted unnamed feedback: %+v", f)
		}
	}
	if _, ok := c.Next(); ok {
		t.Fatal("invalid offer occupied a slot")
	}
	if ok, err := c.Offer(guidance.Example{Witness: witness(1), Feedback: hit}); !ok || err != nil {
		t.Fatalf("invalid offer consumed first hit: %v", err)
	}
}

func TestCorpusIndependentSnapshotsAndPins(t *testing.T) {
	c := guidance.NewCorpus("queue", "v1", 1)
	original := func() guidance.Example {
		return guidance.Example{Witness: witness(math.MaxUint64), Feedback: guidance.Feedback{
			Sites: []string{"sent"}, Max: map[string]int64{"size": 3}, Min: map[string]int64{"age": -1},
		}}
	}
	e := original()
	if ok, err := c.Offer(e); !ok || err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Pinned("sent"); ok {
		t.Fatal("feedback was promoted to a regression")
	}
	if err := c.Pin(" ", e.Witness); err == nil {
		t.Fatal("accepted empty pin name")
	}
	if err := c.Pin("regression", e.Witness); err != nil {
		t.Fatal(err)
	}
	corrupt := func(e guidance.Example) {
		e.Witness.Choices[0].Options[1] = "changed"
		e.Witness.Choices[1].Value = 0
		e.Feedback.Sites[0], e.Feedback.Max["size"], e.Feedback.Min["age"] = "edited", 0, 0
	}
	corrupt(e)
	corrupt(c.Entries()[0])
	if got := c.Entries(); !reflect.DeepEqual(got, []guidance.Example{original()}) {
		t.Fatalf("retained observations changed: %+v", got)
	}
	if ok, err := c.Offer(guidance.Example{Witness: witness(1), Feedback: guidance.Feedback{Sites: []string{"received"}}}); !ok || err != nil {
		t.Fatal(err)
	}
	if err := c.Pin("regression", witness(1)); err == nil {
		t.Fatal("overwrote pinned regression")
	}
	for range 2 {
		w, ok := c.Pinned("regression")
		if !ok || !reflect.DeepEqual(w, original().Witness) {
			t.Fatalf("lost pinned evidence after eviction: %+v", w)
		}
		w.Choices[0].Options[0] = "changed"
	}
}
