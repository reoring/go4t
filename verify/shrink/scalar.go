package shrink

import "context"

// Int64 tries zero and then successively halves a signed stride. A confirmed
// nonzero result cannot move one unit toward zero and keep the failure.
// This is not a guarantee about other, nonmonotone ranges.
func Int64(ctx context.Context, x int64, probe Probe[int64], budget int) (Result[int64], error) {
	// Resume the last successful stride instead of retrying every larger
	// rejected jump. Never negate MinInt64 or take its absolute value.
	stride := x
	return Minimize(ctx, x, Strategy[int64]{
		Clone:   func(x int64) int64 { return x },
		Smaller: func(a, b int64) bool { return 0 <= a && a < b || b < a && a <= 0 },
		Candidates: func(x int64, yield func(int64) bool) {
			for ; x != 0 && stride != 0; stride /= 2 {
				next := x - stride
				if next != 0 && (next < 0) != (x < 0) {
					continue
				}
				if !yield(next) {
					return
				}
			}
		},
	}, probe, budget)
}
