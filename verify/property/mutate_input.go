package property

import (
	"math"
	"math/rand/v2"
	"slices"

	"github.com/reoring/go4t/verify/decision"
)

// MutateInput proposes a distinct, reproducibly encoded neighbor of parent.
// It tries at most one typed list resize and eight single-leaf edits. It
// does not check the suite's preconditions. A false result leaves the caller
// free to generate a fresh input instead.
func MutateInput[T any](codec Codec[T], parent T, seed uint64) (T, bool) {
	var zero T
	if codec.Draw == nil || codec.Equal == nil {
		return zero, false
	}
	choices, err := codec.Pack(parent)
	if err != nil || len(choices) == 0 {
		return zero, false
	}
	base, err := codec.draw(decision.Strict(choices), 0, 0)
	if err != nil || !codec.Equal(parent, base) {
		return zero, false
	}

	rng := rand.New(rand.NewPCG(seed, 1))
	// Resize only a known typed slice, never a length draw in isolation.
	// The codec enforces the bound; a full list still has scalar neighbors.
	if len(choices) == 1 || rng.IntN(2) == 0 {
		var resized any
		switch x := any(base).(type) {
		case []int64:
			resized = resizeList(x, rng)
		case []bool:
			resized = resizeList(x, rng)
		case []float64:
			resized = resizeList(x, rng)
		case []string:
			resized = resizeList(x, rng)
		}
		if resized != nil {
			next := resized.(T)
			if packed, err := codec.Pack(next); err == nil {
				got, err := codec.draw(decision.Strict(packed), 0, 0)
				if err == nil && codec.Equal(next, got) && !codec.Equal(parent, got) {
					return got, true
				}
			}
		}
	}

	// For arbitrary records and nested lists, try one leaf at a time. A
	// constructor may require a different payload, or a map edit may merge
	// keys. Require exact consumption AND the same encoding on the way back.
	start, attempts := rng.IntN(len(choices)), 0
	for i := range choices {
		d := &choices[(start+i)%len(choices)]
		next, ok := mutateLeaf(*d, rng)
		if !ok {
			continue
		}
		old := d.Value
		d.Value = next
		x, err := codec.draw(decision.Strict(choices), 0, 0)
		if err == nil && !codec.Equal(parent, x) {
			packed, err := codec.Pack(x)
			if err == nil && slices.EqualFunc(choices, packed, func(a, b decision.Choice) bool {
				return a.Site == b.Site && a.Kind == b.Kind && a.Width == b.Width && a.Value == b.Value && slices.Equal(a.Options, b.Options)
			}) {
				return x, true
			}
		}
		d.Value = old
		attempts++
		if attempts == 8 {
			break
		}
	}
	return zero, false
}

func resizeList[T any](xs []T, rng *rand.Rand) []T {
	if len(xs) == 0 || rng.IntN(2) == 0 {
		var zero T
		return append(xs[:len(xs):len(xs)], zero)
	}
	i := rng.IntN(len(xs))
	return slices.Concat(xs[:i], xs[i+1:])
}

func mutateLeaf(d decision.Choice, rng *rand.Rand) (uint64, bool) {
	switch d.Kind {
	case "choice": // Includes Bool, enum and sum tags.
		if len(d.Options) > 1 {
			v := uint64(rng.IntN(len(d.Options) - 1))
			if v >= d.Value {
				v++
			}
			return v, true
		}
	case "Int":
		x := int64(d.Value)
		var values [4]int64
		neighbors := values[:0]
		if x > math.MinInt64 {
			neighbors = append(neighbors, x-1)
		}
		if x < math.MaxInt64 {
			neighbors = append(neighbors, x+1)
		}
		if x > math.MinInt64+1 {
			neighbors = append(neighbors, math.MinInt64)
		}
		if x < math.MaxInt64-1 {
			neighbors = append(neighbors, math.MaxInt64)
		}
		return uint64(neighbors[rng.IntN(len(neighbors))]), true
	case "Float", "String.byte", "bits":
		return d.Value ^ (1 << rng.IntN(d.Width)), true
	}
	return 0, false
}
