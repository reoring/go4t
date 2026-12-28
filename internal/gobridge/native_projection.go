package gobridge

import (
	"fmt"
	"slices"
	"strings"

	"github.com/reoring/go4t/internal/native"
)

func projectionHelpers(b *strings.Builder, p *native.Plan, c native.Candidate) error {
	fmt.Fprintf(b, `func _go4tInspect(x %s, _got %s) [%d]_go4tRow {
	var _probe _go4tProbe
	if _probe.run(x) != _got || _probe.calls != %d {
		panic("native projection probe: wrapper result or core count differs")
	}
`, p.InputType, p.OutputType, len(p.Stages), len(p.Stages))
	for i := range p.Stages {
		nativeRow(b, p, c, i)
		fmt.Fprintf(b, "if _probe.rows[%d] != _row%d { panic(%q) }\n", i, i, "native projection probe: row differs for "+p.Stages[i].Alias)
	}
	fmt.Fprintf(b, `return _probe.rows
}
func _go4tInput(x %s) any { return %s }

type _go4tFirst struct { ordinal uint64; value bool }
type _go4tClaim struct {
	ID string "json:\"id\""
	Stage string "json:\"stage\""
	Verdict string "json:\"verdict\""
	Checked uint64 "json:\"checked\""
	True uint64 "json:\"true\""
	False uint64 "json:\"false\""
	Row map[string]bool "json:\"row,omitempty\""
	First *uint64 "json:\"first,omitempty\""
	Inputs []any "json:\"inputs,omitempty\""
	Want any "json:\"want,omitempty\""
	Got any "json:\"got,omitempty\""
	stage, fact int
	observe func(%s) bool
	first map[_go4tRow]_go4tFirst
}
func _go4tClaims() []_go4tClaim {
	return []_go4tClaim{
`, p.InputType, nativeWitness(p.Ref.Input, "x"), p.InputType)
	// These functions close over no harness locals. As with the binding,
	// package constants and imported names resolve in the reference package.
	for _, q := range p.Projection {
		i := slices.IndexFunc(p.Stages, func(s native.Stage) bool { return s.Alias == q.Stage })
		if i < 0 {
			return fmt.Errorf("projection %q: unknown stage %q", q.ID, q.Stage)
		}
		fmt.Fprintf(b, "{ID:%q, Stage:%q, stage:%d, ", q.ID, q.Stage, i)
		text := q.Preserve
		if text != "" {
			b.WriteString("first:make(map[_go4tRow]_go4tFirst), ")
		} else {
			j := slices.Index(p.Stages[i].Axes, q.Fact)
			if j < 0 {
				return fmt.Errorf("projection %q: unknown fact %s.%s", q.ID, q.Stage, q.Fact)
			}
			fmt.Fprintf(b, "fact:%d, ", j)
			text = q.Expect
		}
		fmt.Fprintf(b, "observe:func(x %s) bool { return %s }},\n", p.InputType, text)
	}
	b.WriteString("}\n}\n")
	return nil
}

func projectionSetup(b *strings.Builder, p *native.Plan, d native.Domain, kinds []string) {
	b.WriteString("_result.Projection = _go4tClaims()\n_names := [...][]string{\n")
	for _, stage := range p.Stages {
		b.WriteString("{")
		for _, axis := range stage.Axes {
			fmt.Fprintf(b, "%q,", axis)
		}
		b.WriteString("},\n")
	}
	// Recover a representative from the same axis values used by the raw
	// walk. Keep no copies of input records in the grouping tables.
	fmt.Fprintf(b, "}\n_at := func(n uint64) (x %s) {\n", p.InputType)
	for i := len(d.Axes) - 1; i >= 0; i-- {
		a := d.Axes[i]
		fmt.Fprintf(b, "_go4tSet%s(&%s, _values%d[n %% %d]); n /= %d\n", kinds[i], a.Path, i, len(a.Values), len(a.Values))
	}
	b.WriteString("return x\n}\n")
}

// The outer loop is the existing raw traversal. A failed claim stops at the
// first confirmed difference; all other claims and return comparison proceed.
const projectionStep = `for i := range _result.Projection {
	r := &_result.Projection[i]
	if r.Verdict != "" { continue }
	row, q := _rows[r.stage], r.observe(x)
	r.Checked++
	if q { r.True++ } else { r.False++ }
	if r.first == nil {
		if q == row[r.fact] { continue }
		r.Want, r.Got = q, row[r.fact]
	} else {
		first, found := r.first[row]
		if !found {
			r.first[row] = _go4tFirst{r.Checked-1, q}
			continue
		}
		if first.value == q { continue }
		n := first.ordinal
		y := _at(n)
		if y == x || _go4tInspect(y, _candidate(y))[r.stage] != row || r.observe(y) != first.value {
			_t.Fatal("native projection probe: representative did not reproduce", r.ID)
		}
		r.First, r.Want, r.Got = &n, first.value, q
		r.Inputs = append(r.Inputs, _go4tInput(y))
		r.first = nil
	}
	if again := _at(r.Checked-1); again != x || _go4tInspect(again, _candidate(again))[r.stage] != row || r.observe(again) != q {
		_t.Fatal("native projection probe: mismatch did not reproduce", r.ID)
	}
	r.Inputs = append(r.Inputs, _go4tInput(x))
	r.Row = make(map[string]bool, len(_names[r.stage]))
	for j, name := range _names[r.stage] { r.Row[name] = row[j] }
	r.Verdict = %q
}
`
