// Package discovery connects mathematical law discovery to ordinary go4t proofs.
package discovery

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/reoring/go4t/internal/symbolic"
	v "github.com/reoring/go4t/verify/discovery"
)

// Samples are search hints only. Word is a sequence of event indices.
type sample struct {
	State []int64
	Word  []int
}
type analysis struct {
	*symbolic.Model
	Ints    []int     // original field indices
	Groups  [][]int   // disjoint connected Int field groups, indices sorted
	Deltas  [][]int64 // nil unless all Int updates are constant additions; event by full field index
	Samples []sample
}

type hypothesis struct {
	Law   v.Law `json:"law"`
	Event int   `json:"event"`
	Delta int64 `json:"delta"`
}

type witness struct {
	Events []string `json:"events"`
	Before int64    `json:"before"`
	After  int64    `json:"after"`
}
type reach struct {
	Active *witness `json:"active,omitempty"`
	Entry  *witness `json:"entry,omitempty"`
	Stay   *witness `json:"stay,omitempty"`
}
type repair struct {
	Event      string `json:"event"`
	Field      string `json:"field"`
	Adjustment int64  `json:"adjustment"`
}
type cost struct {
	Branches int `json:"branches"`
	Bytes    int `json:"bytes"`
}

// A plan is a checked full .gt file for a single Law at a designated index.
type plan struct {
	Source []byte
	Cost   cost
}

var errUnproved = errors.New("discovery claim not proved")

type compareResult struct {
	Law        v.Law    `json:"law"` // transported to current schema if comparable
	Status     string   `json:"status"`
	Level      string   `json:"level,omitempty"`
	Transition string   `json:"transition,omitempty"`
	Witness    *witness `json:"witness,omitempty"`
}

// assess checks a fixed law against a model. A failed proof is not a witness.
type assess func(context.Context, v.Law) (proved bool, violation *witness, err error)

func number(x int64) string {
	if x == -1<<63 {
		return "(-9223372036854775807 - 1)"
	}
	if x < 0 {
		return "(" + strconv.FormatInt(x, 10) + ")"
	}
	return strconv.FormatInt(x, 10)
}
func prefix(m *symbolic.Model) string {
	p := "_disc"
	for canonical, source := range m.Program.ModuleNames {
		for strings.HasPrefix(canonical, p) || strings.HasPrefix(source, p) {
			p += "_"
		}
	}
	return p
}

// draft is the common specification, never a search result. Parsing and
// type-checking against the original package fixes the meaning of names.
func draft(m *symbolic.Model, l v.Law, index int) []byte {
	p := prefix(m) + strconv.Itoa(index)
	s, e := p+"State", p+"Event"
	next := "step(" + s + ", " + e + ")"
	measure := func(state string) string {
		xs := make([]string, len(l.Terms))
		for i, t := range l.Terms {
			xs[i] = number(t.Coefficient) + " * " + state + "." + m.Fields[t.Field].Name
		}
		return "(" + strings.Join(xs, " + ") + ")"
	}
	active := func(state string) string {
		var xs []string
		for _, g := range l.Guard {
			f := m.Fields[g.Field]
			x := state + "." + f.Name
			if f.Type == "Bool" {
				if g.Value == 0 {
					x = "!" + x
				}
			} else {
				rest := ""
				if len(m.Enums[f.Type]) > 1 {
					rest = " | _ => false"
				}
				x = "(match " + x + " { " + m.Enums[f.Type][g.Value] + " => true" + rest + " })"
			}
			xs = append(xs, x)
		}
		if len(xs) == 0 {
			return "true"
		}
		return "(" + strings.Join(xs, " && ") + ")"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\n", m.Package)
	level := number(l.Level)
	base := measure("initial()")
	if l.Kind == v.Guarded {
		base = "(if " + active("initial()") + " { " + base + " } else { " + level + " })"
	}
	fmt.Fprintf(&b, "law %sBase() { %s == %s } proof { refl }\n", p, base, level)
	step := func(name, body string) {
		fmt.Fprintf(&b, "law %s%s(%s State, %s Event)", p, name, s, e)
		if m.Allowed != "" {
			fmt.Fprintf(&b, " requires %s(%s, %s)", m.Allowed, s, e)
		}
		// Keep equality in the Boolean goal so a branch or permission that
		// establishes it is available to the ordinary assumption engine.
		if l.Kind == v.Conservation || l.Kind == v.Modular || l.Kind == v.Balance {
			body = "(" + body + ") == true"
		}
		fmt.Fprintf(&b, " { %s } proof { match %s }\n", body, e)
	}
	a, z := measure(s), measure(next)
	switch l.Kind {
	case v.Guarded:
		step("Entry", "(if !"+active(s)+" && "+active(next)+" { "+z+" == "+level+" } else { true }) == true")
		step("Stay", "(if "+active(s)+" && "+active(next)+" && ("+a+" == "+level+") { "+z+" == "+level+" } else { true }) == true")
	case v.Affine:
		step("Step", "(if "+a+" == "+level+" { "+z+" == "+level+" } else { true }) == true")
	case v.Balance:
		var flow []string
		for i, name := range m.Events {
			flow = append(flow, name+" => "+number(l.Flow[i]))
		}
		step("Step", z+" == "+a+" + (match "+e+" { "+strings.Join(flow, " | ")+" })")
	default:
		step("Step", z+" == "+a)
	}
	return []byte(b.String())
}

func terms(c []int64) []v.Term {
	var out []v.Term
	for i, x := range c {
		if x != 0 {
			out = append(out, v.Term{Field: i, Coefficient: x})
		}
	}
	return out
}
func observation(kind string, ts []v.Term, start []int64) v.Law {
	l := v.Law{Kind: kind, Terms: slices.Clone(ts)}
	l.Level = l.Measure(start)
	return l
}
