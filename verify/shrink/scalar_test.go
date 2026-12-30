package shrink_test

import (
	"context"
	"math"
	"testing"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/shrink"
)

func TestInt64Boundaries(t *testing.T) {
	wrap := func(x int64) bool { return x > 0 && x+x < x || x < 0 && x+x > x }
	for _, tc := range []struct {
		name        string
		start, want int64
		fails       func(int64) bool
	}{
		{"narrow", 100000, math.MaxInt16 + 1, func(x int64) bool { return int64(int16(x)) != x }},
		{"positive wrap", math.MaxInt64, 1 << 62, wrap},
		{"negative wrap", math.MinInt64, -(1 << 62) - 1, wrap},
		{"minimum only", math.MinInt64, math.MinInt64, func(x int64) bool { return x == math.MinInt64 }},
		{"maximum only", math.MaxInt64, math.MaxInt64, func(x int64) bool { return x == math.MaxInt64 }},
		{"negative unit", math.MinInt64, -1, func(x int64) bool { return x < 0 }},
		{"zero", math.MinInt64, 0, func(int64) bool { return true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var last int64
			probe := func(_ context.Context, x int64) (verify.Assessment, error) {
				if tc.start < 0 && x > 0 || tc.start > 0 && x < 0 {
					t.Fatalf("crossed zero: %d -> %d", tc.start, x)
				}
				last = x
				a := verify.Assessment{Subject: "int64", Protocol: tc.name, Outcome: verify.Passed}
				if tc.fails(x) {
					a.Outcome = verify.Failed
					a.Failure = verify.FailureID{Domain: "arithmetic", Property: tc.name, Kind: "range"}
				}
				return a, nil
			}
			got, err := shrink.Int64(context.Background(), tc.start, probe, 192)
			t.Logf("%d -> %d in %d probes", tc.start, got.Witness, got.Calls)
			if err != nil || !got.Minimal || got.Witness != tc.want || last != tc.want || !tc.fails(last) {
				t.Fatalf("%d -> %+v; last %d, want %d: %v", tc.start, got, last, tc.want, err)
			}
			if last > 0 && tc.fails(last-1) || last < 0 && tc.fails(last+1) {
				t.Fatalf("neighbor toward zero still fails at %d", last)
			}
		})
	}
}
