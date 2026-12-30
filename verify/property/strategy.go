package property

import (
	"math"
	"math/bits"
	"slices"
	"unicode/utf8"

	"github.com/reoring/go4t/verify/shrink"
)

func scalarStrategy[T any](smaller func(T, T) bool, candidates func(T, func(T) bool)) *shrink.Strategy[T] {
	return &shrink.Strategy[T]{Clone: func(x T) T { return x }, Smaller: smaller, Candidates: candidates}
}

// IntStrategy tries zero, the unit of the same sign, then successively
// smaller jumps toward zero. No negation of MinInt64 is necessary.
func IntStrategy() *shrink.Strategy[int64] {
	return scalarStrategy(func(a, b int64) bool { return 0 <= a && a < b || b < a && a <= 0 }, func(x int64, yield func(int64) bool) {
		if x == 0 || !yield(0) {
			return
		}
		unit := int64(1)
		if x < 0 {
			unit = -1
		}
		if x == unit || !yield(unit) {
			return
		}
		for step := x / 2; step != 0; step /= 2 {
			if next := x - step; next != unit && !yield(next) {
				return
			}
		}
	})
}

// BoolStrategy tries false for true.
func BoolStrategy() *shrink.Strategy[bool] {
	return scalarStrategy(func(a, b bool) bool { return !a && b }, func(x bool, yield func(bool) bool) {
		if x {
			yield(false)
		}
	})
}

// FloatStrategy tries both signed zeros and units. Rank by magnitude bits
// then sign, retaining a strict order even for NaNs and signed zero.
func FloatStrategy() *shrink.Strategy[float64] {
	rank := func(x float64) uint64 { return bits.RotateLeft64(math.Float64bits(x), 1) }
	return scalarStrategy(func(a, b float64) bool { return rank(a) < rank(b) }, func(x float64, yield func(float64) bool) {
		for _, v := range [...]float64{0, math.Copysign(0, -1), 1, -1} {
			if rank(v) >= rank(x) || !yield(v) {
				return
			}
		}
	})
}

// StringStrategy tries the empty string and single-rune deletions.
func StringStrategy() *shrink.Strategy[string] {
	return scalarStrategy(func(a, b string) bool { return len(a) < len(b) }, func(x string, yield func(string) bool) {
		if x == "" || !yield("") {
			return
		}
		for i := range x {
			_, n := utf8.DecodeRuneInString(x[i:])
			if n != len(x) && !yield(x[:i]+x[i+n:]) {
				return
			}
		}
	})
}

// ListStrategy tries the empty list, single deletions, then one element at
// a time. Supply the element codec's equality for lexicographic ordering;
// pass nil, nil for deletion alone on immutable elements.
func ListStrategy[T any](element *shrink.Strategy[T], equal func(T, T) bool) *shrink.Strategy[[]T] {
	return &shrink.Strategy[[]T]{
		Clone: func(x []T) []T {
			out := slices.Clone(x)
			if element != nil {
				for i, v := range x {
					out[i] = element.Clone(v)
				}
			}
			return out
		},
		Smaller: func(a, b []T) bool {
			if len(a) != len(b) {
				return len(a) < len(b)
			}
			if element != nil {
				for i := range a {
					if !equal(a[i], b[i]) {
						return element.Smaller(a[i], b[i])
					}
				}
			}
			return false
		},
		Candidates: func(x []T, yield func([]T) bool) {
			if len(x) == 0 || !yield([]T{}) {
				return
			}
			// Minimize clones accepted values and isolates every probe.
			buf := slices.Clone(x)
			if len(x) > 1 {
				for i := range x {
					if !yield(append(buf[:i], x[i+1:]...)) {
						return
					}
					buf[i] = x[i]
				}
			}
			if element == nil {
				return
			}
			for i, v := range x {
				more := true
				element.Candidates(v, func(next T) bool {
					buf[i] = next
					more = yield(buf)
					return more
				})
				if !more {
					return
				}
				buf[i] = v
			}
		},
	}
}

// TreeStrategy replaces the root by the empty tree or either subtree.
// Node values are immutable. Minimality concerns only these replacements.
func TreeStrategy[T any]() *shrink.Strategy[*Node[T]] {
	var clone func(*Node[T]) *Node[T]
	clone = func(n *Node[T]) *Node[T] {
		if n == nil {
			return nil
		}
		return &Node[T]{n.Value, clone(n.Left), clone(n.Right)}
	}
	return &shrink.Strategy[*Node[T]]{
		Clone:   clone,
		Smaller: func(a, b *Node[T]) bool { return b != nil && (a == nil || a == b.Left || a == b.Right) },
		Candidates: func(n *Node[T], yield func(*Node[T]) bool) {
			if n == nil || !yield(nil) || n.Left != nil && !yield(n.Left) {
				return
			}
			if n.Right != nil {
				yield(n.Right)
			}
		},
	}
}
