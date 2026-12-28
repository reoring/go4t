package verification

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/native"
	"github.com/reoring/go4t/verify"
)

// The private projection carries a representative ordinal for independent
// input validation. Never decode this directly into public claim results.
type rawReport struct {
	native.RawEvidence
	Claims []rawClaim `json:"projection"`
}

type rawClaim struct {
	ID      string          `json:"id"`
	Stage   string          `json:"stage"`
	Verdict verify.Verdict  `json:"verdict"`
	Checked uint64          `json:"checked"`
	True    *uint64         `json:"true"`
	False   *uint64         `json:"false"`
	Row     map[string]bool `json:"row,omitempty"`
	First   *uint64         `json:"first,omitempty"`
	Inputs  []any           `json:"inputs,omitempty"`
	Want    *bool           `json:"want,omitempty"`
	Got     *bool           `json:"got,omitempty"`
}

func (w rawReport) validate(p *native.Plan, d native.Domain) (native.RawEvidence, error) {
	if w.Verdict == verify.Counterexample && (!inputAt(w.Inputs[0], d, w.Checked-1) || reflect.DeepEqual(w.Want, w.Got)) {
		return native.RawEvidence{}, fmt.Errorf("invalid native raw comparison witness")
	}
	if len(w.Claims) != len(p.Projection) || len(w.Claims) == 0 && w.Claims != nil {
		return native.RawEvidence{}, fmt.Errorf("invalid native projection evidence: expected %d claims, got %d", len(p.Projection), len(w.Claims))
	}
	if len(w.Claims) == 0 {
		return w.RawEvidence, nil
	}
	r := make([]contract.ProjectionResult, len(w.Claims))
	for i, q := range p.Projection {
		s := slices.IndexFunc(p.Stages, func(s native.Stage) bool { return s.Alias == q.Stage })
		c := &w.Claims[i]
		if s < 0 || c.ID != q.ID || c.Stage != q.Stage || !c.valid(q, p.Stages[s].Axes, w.RawEvidence, d) {
			return native.RawEvidence{}, fmt.Errorf("invalid native projection evidence for %q at index %d", q.ID, i)
		}
		r[i] = contract.ProjectionResult{
			ID: c.ID, Stage: c.Stage, True: *c.True, False: *c.False, Row: c.Row,
			Report: verify.Report{Verdict: c.Verdict, Checked: c.Checked, Inputs: c.Inputs},
		}
		if c.Verdict == verify.Bounded {
			r[i].Reason = "raw comparison stopped before completing projection"
		}
		if c.Verdict == verify.Counterexample {
			r[i].Want, r[i].Got = *c.Want, *c.Got
			if c.First != nil {
				// Validated ordinals use distinct axis values in declaration order.
				stride := d.Expected
				for _, a := range d.Axes {
					n := uint64(len(a.Values))
					stride /= n
					if (*c.First/stride)%n != ((c.Checked-1)/stride)%n {
						r[i].Paths = append(r[i].Paths, a.Path)
					}
				}
			}
		}
	}
	w.RawEvidence.Projection = r
	return w.RawEvidence, nil
}

func (c *rawClaim) valid(q contract.Projection, axes []string, raw native.RawEvidence, d native.Domain) bool {
	if c.Checked == 0 || c.Checked > raw.Checked || c.True == nil || c.False == nil || *c.True > c.Checked || *c.False != c.Checked-*c.True {
		return false
	}
	if c.Verdict != verify.Counterexample {
		if c.Checked != raw.Checked || c.Row != nil || c.First != nil || c.Inputs != nil || c.Want != nil || c.Got != nil {
			return false
		}
		return c.Verdict == verify.Exhaustive && c.Checked == d.Expected || c.Verdict == verify.Bounded && c.Checked < d.Expected
	}
	if c.Want == nil || c.Got == nil || *c.Want == *c.Got || !validRow(c.Row, axes) {
		return false
	}
	if c.Checked == raw.Checked && raw.Verdict == verify.Counterexample && !maps.Equal(c.Row, raw.Facts[c.Stage]) {
		return false
	}
	if q.Preserve == "" {
		got, ok := c.Row[q.Fact]
		return ok && got == *c.Got && (*c.Want && *c.True > 0 || !*c.Want && *c.False > 0) &&
			c.First == nil && len(c.Inputs) == 1 && inputAt(c.Inputs[0], d, c.Checked-1)
	}
	// Two distinct executions reached this same stage row, so coverage of
	// that stage must be strictly smaller than the raw prefix.
	return *c.True > 0 && *c.False > 0 && raw.Covered[c.Stage] < raw.Checked &&
		c.First != nil && *c.First < c.Checked-1 && len(c.Inputs) == 2 &&
		inputAt(c.Inputs[0], d, *c.First) && inputAt(c.Inputs[1], d, c.Checked-1)
}

func validRow(row map[string]bool, axes []string) bool {
	if len(row) != len(axes) {
		return false
	}
	for _, name := range axes {
		if _, ok := row[name]; !ok {
			return false
		}
	}
	return true
}

// Check exact values at one mixed-radix index without walking the product or
// converting large integers to floats. Domain paths and sizes were preflighted.
func inputAt(input any, d native.Domain, ordinal uint64) bool {
	record, ok := input.(map[string]any)
	if ok != (len(d.Axes) == 0 || d.Axes[0].Path != "x") || ok && len(record) != len(d.Axes) {
		return false
	}
	for i := len(d.Axes) - 1; i >= 0; i-- {
		a := d.Axes[i]
		n := uint64(len(a.Values))
		got := input
		if ok {
			got = record[strings.TrimPrefix(a.Path, "x.")]
		}
		var want any
		if contract.DecodeStrict(a.Values[ordinal%n], &want) != nil || !reflect.DeepEqual(want, got) {
			return false
		}
		ordinal /= n
	}
	return ordinal == 0
}
