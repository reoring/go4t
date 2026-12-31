package replay_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/reoring/go4t/replay"
)

func TestSeparatePrivateContrast(t *testing.T) {
	before := map[string]bool{"receipt": false, "cached": false, "retried": false}
	pairs := []replay.Contrast{
		{BeforeLeft: before, BeforeRight: map[string]bool{"receipt": true, "cached": true, "retried": false}},
		{BeforeLeft: before, BeforeRight: map[string]bool{"receipt": true, "cached": false, "retried": true}},
	}
	prices := map[string]uint64{"receipt": 9, "cached": 1, "retried": 2}
	r, err := replay.Separate(pairs, prices, 500)
	if err != nil || !r.Complete || r.Cost != 3 || !slices.Equal(r.Fields, []string{"cached", "retried"}) {
		t.Fatal(r, err)
	}
	data, err := json.Marshal(pairs)
	if err != nil {
		t.Fatal(err)
	}
	var redacted []replay.Contrast
	if err := json.Unmarshal(data, &redacted); err != nil {
		t.Fatal(err)
	}
	r, err = replay.Separate(redacted, prices, 500)
	if err != nil || r.Complete || r.Bounded || len(r.Fields) != 0 {
		t.Fatalf("redaction invented a separator: %+v %v", r, err)
	}
}
