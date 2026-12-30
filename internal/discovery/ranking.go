package discovery

import (
	"bytes"
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"

	v "github.com/reoring/go4t/verify/discovery"
)

// front takes checked alternatives for one law at one index. Source order
// breaks ties for selection, but equal costs do not dominate one another.
func front(plans []plan) []plan {
	if len(plans) < 2 {
		return plans
	}
	ranked := slices.Clone(plans)
	slices.SortFunc(ranked, func(a, b plan) int {
		if c := cmp.Compare(a.Cost.Branches, b.Cost.Branches); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Cost.Bytes, b.Cost.Bytes); c != 0 {
			return c
		}
		return bytes.Compare(a.Source, b.Source)
	})

	// In this order a new cost must improve on the smallest byte count so far.
	out := ranked[:1]
	for _, p := range ranked[1:] {
		best := out[len(out)-1].Cost
		if p.Cost.Bytes < best.Bytes || p.Cost == best {
			out = append(out, p)
		}
	}
	clear(ranked[len(out):])
	return out
}

// describe renders a validated law. A balance describes changes of the
// original signed observation, not an equality fixed at its initial level.
func describe(s v.Schema, l v.Law) string {
	var b strings.Builder
	switch l.Kind {
	case v.Balance:
		b.WriteString("initial(")
		for i, t := range l.Terms {
			rankingAdd(&b, i == 0, t.Coefficient, s.Fields[t.Field].Name)
		}
		b.WriteString(") == ")
		b.WriteString(strconv.FormatInt(l.Level, 10))
		b.WriteString("; change per allowed event: ")
		for i, delta := range l.Flow {
			if i != 0 {
				b.WriteString(", ")
			}
			b.WriteString(s.Events[i])
			b.WriteByte(' ')
			if delta > 0 {
				b.WriteByte('+')
			}
			b.WriteString(strconv.FormatInt(delta, 10))
		}
		return b.String()
	case v.Guarded:
		b.WriteByte('(')
		for i, g := range l.Guard {
			if i != 0 {
				b.WriteString(" && ")
			}
			f := s.Fields[g.Field]
			if f.Type == "Bool" {
				if g.Value == 0 {
					b.WriteByte('!')
				}
				b.WriteString(f.Name)
			} else {
				b.WriteString(f.Name)
				b.WriteString(" == ")
				b.WriteString(s.Enums[f.Type][g.Value])
			}
		}
		b.WriteString(") => (")
	}

	// Move terms across the equality, never divide out a common factor.
	side := func(negative bool, constant int64) {
		start := b.Len()
		for _, t := range l.Terms {
			c := t.Coefficient
			if (c < 0) != negative {
				continue
			}
			if negative {
				c = rankingNegate(c)
			}
			rankingAdd(&b, b.Len() == start, c, s.Fields[t.Field].Name)
		}
		if constant != 0 || b.Len() == start {
			rankingAdd(&b, b.Len() == start, constant, "")
		}
	}
	negative := rankingNegativeLeft(l.Terms)
	level := l.Level
	if negative {
		level = rankingNegate(level)
	}
	side(negative, 0)
	b.WriteString(" == ")
	side(!negative, level)
	if l.Kind == v.Guarded {
		b.WriteByte(')')
	}
	return b.String()
}

// Prefer the smaller nonempty side, isolating a unit variable when possible.
func rankingNegativeLeft(ts []v.Term) bool {
	neg := 0
	for _, t := range ts {
		if t.Coefficient < 0 {
			neg++
		}
	}
	pos := len(ts) - neg
	if neg == 0 || pos == 0 {
		return pos == 0
	}
	if neg != pos {
		return neg < pos
	}
	if neg == 1 {
		for _, t := range ts {
			if t.Coefficient == 1 || t.Coefficient == -1 {
				return t.Coefficient < 0
			}
		}
	}
	return ts[0].Coefficient < 0
}

func rankingNegate(n int64) int64 {
	if n == math.MinInt64 {
		return n // its own additive inverse in wrapping Int
	}
	return -n
}

// An empty field denotes the constant term.
func rankingAdd(b *strings.Builder, first bool, c int64, field string) {
	if c < 0 && c != math.MinInt64 {
		if first {
			b.WriteByte('-')
		} else {
			b.WriteString(" - ")
		}
		c = -c
	} else if !first {
		b.WriteString(" + ")
	}
	if field == "" || c != 1 {
		n := strconv.FormatInt(c, 10)
		if c == math.MinInt64 && (!first || field != "") {
			n = "(" + n + ")"
		}
		b.WriteString(n)
		if field != "" {
			b.WriteString(" * ")
		}
	}
	b.WriteString(field)
}
