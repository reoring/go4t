package property

import (
	"errors"
	"math"
	"slices"
	"strings"

	"github.com/reoring/go4t/rt/testrt"
	"github.com/reoring/go4t/verify/decision"
)

// Int uses sample(N)'s signed 64-bit edge schedule. Offsets distinguish
// independent fields at the same trial index and must be nonnegative.
func Int(site string, offset int64) Codec[int64] {
	return scalar(site, "Int", offset, testrt.SampleInt, func(x int64) uint64 { return uint64(x) }, func(x uint64) int64 { return int64(x) })
}

// Float records and compares all 64 bits, including NaN payloads and -0.
func Float(site string, offset int64) Codec[float64] {
	return scalar(site, "Float", offset, testrt.SampleFloat, math.Float64bits, math.Float64frombits)
}

var errSample = errors.New("property requires a nonnegative sample index and offset")

func scalar[T any](site, kind string, offset int64, sample func(any, any, any) any, pack func(T) uint64, unpack func(uint64) T) Codec[T] {
	return Codec[T]{
		Draw: func(t *decision.Tape, seed, index int64) (T, error) {
			if index < 0 || offset < 0 {
				return unpack(0), errSample
			}
			bits, err := t.Input(site, kind, 64, func() uint64 { return pack(sample(seed, index, offset).(T)) })
			return unpack(bits), err
		},
		Encode: func(t *decision.Tape, x T) error {
			_, err := t.Input(site, kind, 64, func() uint64 { return pack(x) })
			return err
		},
		Equal: func(a, b T) bool { return pack(a) == pack(b) },
	}
}

// String frames up to 255 bytes (sample(N) generates at most eleven runes).
// Byte framing also preserves embedded NULs and non-UTF-8 regression inputs.
func String(site string, offset int64) Codec[string] {
	text := func(t *decision.Tape, generate func() string) (string, error) {
		var value string
		n, err := t.Input(site, "String.length", 8, func() uint64 {
			value = generate()
			return uint64(len(value))
		})
		if err != nil || n == 0 {
			return "", err
		}
		// Only strict replay needs to assemble the bytes from scratch.
		var decoded strings.Builder
		if value == "" {
			decoded.Grow(int(n))
		}
		for i := range n {
			b, err := t.Input(site, "String.byte", 8, func() uint64 { return uint64(value[i]) })
			if err != nil {
				return "", err
			}
			if value == "" {
				decoded.WriteByte(byte(b))
			}
		}
		if value == "" {
			return decoded.String(), nil
		}
		return value, nil
	}
	return Codec[string]{
		Draw: func(t *decision.Tape, seed, index int64) (string, error) {
			if index < 0 || offset < 0 {
				return "", errSample
			}
			return text(t, func() string { return testrt.SampleString(seed, index, offset).(string) })
		},
		Encode: func(t *decision.Tape, x string) error {
			_, err := text(t, func() string { return x })
			return err
		},
		Equal: func(a, b string) bool { return a == b },
	}
}

// Bool samples true before false at offset zero.
func Bool(site string, offset int64) Codec[bool] {
	return Convert(selection(site, offset, []string{"true", "false"}), func(i int) bool { return i == 0 }, func(x bool) int {
		if x {
			return 0
		}
		return 1
	})
}

// Enum samples distinct, ordered constructor names. Reordering or renaming
// a constructor invalidates old tapes even if the number of choices is equal.
func Enum[T ~string](site string, offset int64, values ...T) Codec[T] {
	names := make([]string, len(values))
	for i, v := range values {
		names[i] = string(v)
	}
	return Convert(selection(site, offset, names), func(i int) T { return T(names[i]) }, func(x T) int { return slices.Index(names, string(x)) })
}

func selection(site string, offset int64, names []string) Codec[int] {
	return Codec[int]{
		Draw: func(t *decision.Tape, seed, index int64) (int, error) {
			if index < 0 || offset < 0 {
				return 0, errSample
			}
			return t.Select(site, names, func() int { return int(testrt.SampleChoice(seed, index, offset, int64(len(names))).(int64)) })
		},
		Encode: func(t *decision.Tape, i int) error {
			_, err := t.Select(site, names, func() int { return i })
			return err
		},
		Equal: func(a, b int) bool { return a == b },
	}
}
