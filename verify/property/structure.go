package property

import (
	"cmp"
	"errors"
	"maps"
	"math"
	"math/bits"
	"slices"
	"strconv"

	"github.com/reoring/go4t/rt/testrt"
	"github.com/reoring/go4t/verify/decision"
)

// Convert changes the representation of a codec. Build and split must be
// inverses on the domain; equality is inherited from the source codec.
func Convert[A, T any](source Codec[A], build func(A) T, split func(T) A) Codec[T] {
	return Codec[T]{
		Draw: func(t *decision.Tape, seed, index int64) (T, error) {
			x, err := source.Draw(t, seed, index)
			if err != nil {
				var zero T
				return zero, err
			}
			return build(x), nil
		},
		Encode: func(t *decision.Tape, x T) error { return source.Encode(t, split(x)) },
		Equal:  func(a, b T) bool { return source.Equal(split(a), split(b)) },
	}
}

// Record combines two fields in declaration order. Nest records for more
// fields; provide a separate site and offset for each scalar field.
func Record[A, B, T any](a Codec[A], b Codec[B], build func(A, B) T, split func(T) (A, B)) Codec[T] {
	return Codec[T]{
		Draw: func(t *decision.Tape, seed, index int64) (T, error) {
			var zero T
			x, err := a.Draw(t, seed, index)
			if err != nil {
				return zero, err
			}
			y, err := b.Draw(t, seed, index)
			if err != nil {
				return zero, err
			}
			return build(x, y), nil
		},
		Encode: func(t *decision.Tape, value T) error {
			x, y := split(value)
			if err := a.Encode(t, x); err != nil {
				return err
			}
			return b.Encode(t, y)
		},
		Equal: func(x, y T) bool {
			ax, bx := split(x)
			ay, by := split(y)
			return a.Equal(ax, ay) && b.Equal(bx, by)
		},
	}
}

// Constant is a zero-draw constructor with Go equality, e.g. a nil leaf.
func Constant[T comparable](value T) Codec[T] {
	return Codec[T]{
		Draw: func(*decision.Tape, int64, int64) (T, error) { return value, nil },
		Encode: func(_ *decision.Tape, x T) error {
			if x != value {
				return errors.New("input differs from property constant")
			}
			return nil
		},
		Equal: func(a, b T) bool { return a == b },
	}
}

// Sum selects a constructor (normally Enum), then draws only its payload.
// The payload codec builds the whole variant, whose tag must match the draw.
func Sum[K comparable, T any](tags Codec[K], tag func(T) K, payload func(K) Codec[T]) Codec[T] {
	return Codec[T]{
		Draw: func(t *decision.Tape, seed, index int64) (T, error) {
			k, err := tags.Draw(t, seed, index)
			if err != nil {
				var zero T
				return zero, err
			}
			v, err := payload(k).Draw(t, seed, index)
			if err == nil && tag(v) != k {
				return v, errors.New("property payload has wrong constructor")
			}
			return v, err
		},
		Encode: func(t *decision.Tape, v T) error {
			k := tag(v)
			if err := tags.Encode(t, k); err != nil {
				return err
			}
			return payload(k).Encode(t, v)
		},
		Equal: func(a, b T) bool {
			k := tag(a)
			return k == tag(b) && payload(k).Equal(a, b)
		},
	}
}

func child(offset int64, i int) int64 {
	return (offset*131 + int64(i) + 1) & math.MaxInt64
}

// List draws a length from zero through max, then immutable elements in
// order. The element factory receives a distinct sample offset per position;
// its domain and equality must be independent of the offset.
func List[T any](site string, offset int64, max int, element func(int64) Codec[T]) Codec[[]T] {
	if max < 0 || max == math.MaxInt {
		return invalidBound[[]T]()
	}
	// Bind the exact maximum even when two bounds use the same width.
	// Don't materialize or record max+1 decimal strings for every list.
	kind := "List.length/" + strconv.Itoa(max)
	width := bits.Len(uint(max))
	if width == 0 {
		width = 1
	}
	return Codec[[]T]{
		Draw: func(t *decision.Tape, seed, index int64) ([]T, error) {
			if index < 0 || offset < 0 {
				return nil, errSample
			}
			n, err := t.Input(site, kind, width, func() uint64 {
				return uint64(testrt.SampleChoice(seed, index, offset, int64(max+1)).(int64))
			})
			if err != nil {
				return nil, err
			}
			if n > uint64(max) {
				return nil, decision.ErrDrift
			}
			values := make([]T, n)
			for i := range values {
				values[i], err = element(child(offset, i)).Draw(t, seed, index)
				if err != nil {
					return nil, err
				}
			}
			return values, nil
		},
		Encode: func(t *decision.Tape, values []T) error {
			if len(values) > max {
				return errors.New("property list exceeds its bound")
			}
			if _, err := t.Input(site, kind, width, func() uint64 { return uint64(len(values)) }); err != nil {
				return err
			}
			for i, v := range values {
				if err := element(child(offset, i)).Encode(t, v); err != nil {
					return err
				}
			}
			return nil
		},
		Equal: func(a, b []T) bool { return slices.EqualFunc(a, b, element(child(offset, 0)).Equal) },
	}
}

type pair[A, B any] struct {
	first  A
	second B
}

func together[A, B any](a Codec[A], b Codec[B]) Codec[pair[A, B]] {
	return Record(a, b, func(x A, y B) pair[A, B] { return pair[A, B]{x, y} }, func(p pair[A, B]) (A, B) { return p.first, p.second })
}

// Map follows mapFromList: later entries win. Packing uses sorted key order,
// independent of Go's map iteration order. Keys must have a total Go order.
func Map[K interface {
	~string | ~int | ~int8 | ~int16 | ~int32 | ~int64 | ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr
}, V any](site string, offset int64, max int, key func(int64) Codec[K], value func(int64) Codec[V]) Codec[map[K]V] {
	pairs := List(site, offset, max, func(o int64) Codec[pair[K, V]] {
		return together(key(child(o, 0)), value(child(o, 1)))
	})
	codec := Convert(pairs, func(entries []pair[K, V]) map[K]V {
		m := make(map[K]V, len(entries))
		for _, p := range entries {
			m[p.first] = p.second
		}
		return m
	}, func(m map[K]V) []pair[K, V] {
		entries := make([]pair[K, V], 0, len(m))
		for k, v := range m {
			entries = append(entries, pair[K, V]{k, v})
		}
		slices.SortFunc(entries, func(a, b pair[K, V]) int { return cmp.Compare(a.first, b.first) })
		return entries
	})
	codec.Equal = func(a, b map[K]V) bool { return maps.EqualFunc(a, b, value(child(child(offset, 0), 1)).Equal) }
	return codec
}

// Node is a binary tree with nil representing the empty constructor.
type Node[T any] struct {
	Value       T
	Left, Right *Node[T]
}

// Tree samples at most depth nonempty nodes along any root-to-leaf path.
// Only the empty constructor is admissible at depth zero; the tape records
// that restricted alphabet too. Child codecs are built lazily.
func Tree[T any](site string, offset int64, depth int, value func(int64) Codec[T]) Codec[*Node[T]] {
	if depth < 0 {
		return invalidBound[*Node[T]]()
	}
	names := []string{"empty", "node"}
	if depth == 0 {
		names = names[:1]
	}
	return Sum(Enum(site, offset, names...), func(n *Node[T]) string {
		if n == nil {
			return "empty"
		}
		return "node"
	}, func(tag string) Codec[*Node[T]] {
		if tag == "empty" {
			return Constant[*Node[T]](nil)
		}
		children := together(Tree(site, child(offset, 1), depth-1, value), Tree(site, child(offset, 2), depth-1, value))
		return Record(value(child(offset, 0)), children, func(v T, kids pair[*Node[T], *Node[T]]) *Node[T] {
			return &Node[T]{v, kids.first, kids.second}
		}, func(n *Node[T]) (T, pair[*Node[T], *Node[T]]) {
			return n.Value, pair[*Node[T], *Node[T]]{n.Left, n.Right}
		})
	})
}

func invalidBound[T any]() Codec[T] {
	err := errors.New("invalid property size bound")
	return Codec[T]{
		Draw:   func(*decision.Tape, int64, int64) (T, error) { var zero T; return zero, err },
		Encode: func(*decision.Tape, T) error { return err },
		Equal:  func(T, T) bool { return false },
	}
}
