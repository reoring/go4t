package temporal_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

// Every state 0 or 1 is reachable and pending; 2 is the goal. Independently
// of SCC decomposition, saturate a walk's finite summaries. A closed walk
// must have actually taken every obligation accumulated in the summary.
func violation(next [2][2]int, weak, strong int) bool {
	type mark struct{ at, every, some, taken int }
	for start := range 2 {
		q := []mark{{at: start, every: weak}}
		seen := map[mark]bool{q[0]: true}
		for head := 0; head < len(q); head++ {
			m := q[head]
			enabled := 0
			for i, dest := range next[m.at] {
				if dest >= 0 {
					enabled |= 1 << i
				}
			}
			// The third edge goes from 0 to 1 without credit. A real
			// terminal (only possible at 1) remains there forever.
			if m.at == 1 && enabled == 0 {
				return true
			}
			for i := range 3 {
				dest, taken := 1, m.taken
				if i == 2 {
					if m.at != 0 {
						continue
					}
				} else {
					dest = next[m.at][i]
					taken |= 1 << i
				}
				if dest < 0 || dest == 2 {
					continue
				}
				v := mark{dest, m.every & enabled, m.some | enabled, taken}
				if dest == start && (v.every|v.some&strong)&^taken == 0 {
					return true
				}
				if !seen[v] {
					seen[v] = true
					q = append(q, v)
				}
			}
		}
	}
	return false
}

func TestCheckAgainstWalkSummaries(t *testing.T) {
	names := []string{"A", "B", "start"}
	for code := range 256 {
		var next [2][2]int
		for i := range next {
			for j := range next[i] {
				next[i][j] = (code>>(4*i+2*j))&3 - 1
			}
		}
		m := temporal.Model[int]{Names: names, Trigger: func(s int) bool { return s < 2 }, Goal: func(s int) bool { return s == 2 },
			Allowed: func(s, e int) bool {
				if e == 2 {
					return s == 0
				}
				return s < 2 && next[s][e] >= 0
			},
			Step: func(s, e int) int {
				if e == 2 {
					return 1
				}
				return next[s][e]
			},
		}
		var solutions []temporal.Fairness
		var suggestion *temporal.Suggestion
		for weak := range 4 {
			for strong := range 4 {
				if weak&strong != 0 {
					continue
				}
				var f temporal.Fairness
				for i, name := range names[:2] {
					if weak&(1<<i) != 0 {
						f.Weak = append(f.Weak, name)
					}
					if strong&(1<<i) != 0 {
						f.Strong = append(f.Strong, name)
					}
				}
				opts := temporal.Options{Depth: -1, Fairness: f, Candidates: names[:2], Suggest: weak|strong == 0}
				r := temporal.Check(m, opts)
				if opts.Suggest {
					suggestion = r.Suggestion
				}
				if violation(next, weak, strong) {
					if r.Verdict != verify.Counterexample || r.Witness == nil {
						t.Fatalf("graph=%d %+v: missing violation: %+v", code, f, r)
					}
					opts.Replay = &r.Witness.Lasso
					opts.Suggest = false
					if rr := temporal.Check(m, opts); rr.Verdict != verify.Counterexample {
						t.Fatalf("graph=%d %+v: replay failed: %+v", code, f, rr)
					}
				} else {
					if r.Verdict != verify.Exhaustive {
						t.Fatalf("graph=%d %+v: false violation: %+v", code, f, r)
					}
					solutions = append(solutions, f)
				}
			}
		}
		if suggestion == nil || (len(solutions) == 0) != (suggestion.Impossible != nil) {
			t.Fatalf("graph=%d: wrong synthesis feasibility: %+v", code, suggestion)
		}
		if len(solutions) == 0 {
			continue
		}
		rank := func(f temporal.Fairness, s string) int {
			if slices.Contains(f.Strong, s) {
				return 2
			}
			if slices.Contains(f.Weak, s) {
				return 1
			}
			return 0
		}
		selected := suggestion.Fairness
		found := false
		for _, s := range solutions {
			a, b := rank(s, "A")-rank(selected, "A"), rank(s, "B")-rank(selected, "B")
			if a == 0 && b == 0 {
				found = true
			} else if a <= 0 && b <= 0 {
				t.Fatalf("graph=%d: %+v weaker than %+v", code, s, selected)
			}
		}
		if !found || !suggestion.Minimal {
			t.Fatalf("graph=%d: insufficient solution: %+v", code, suggestion)
		}
	}
}

func TestResponseBoundary(t *testing.T) {
	for _, tc := range []struct {
		trigger, goal uint
		next          []int
		want          verify.Verdict
	}{
		{1, 0, []int{1, 2, 1}, verify.Counterexample},    // fleeting trigger
		{2, 1, []int{1, 0}, verify.Exhaustive},           // pending-only sink is not terminal
		{1, 1, []int{1, 1}, verify.Exhaustive},           // current state suffices
		{2, 0, []int{0, 1}, verify.Unknown},              // trigger unreachable
		{2, 0, []int{1, 0}, verify.Counterexample},       // prefix re-entry
		{5, 2, []int{1, 2, 3, 3}, verify.Counterexample}, // earlier response cannot fulfill new request
	} {
		t.Run(fmt.Sprintf("%d-%d-%v", tc.trigger, tc.goal, tc.next), func(t *testing.T) {
			m := temporal.Model[int]{Names: []string{"tick"}, Trigger: func(s int) bool { return tc.trigger&(1<<s) != 0 }, Goal: func(s int) bool { return tc.goal&(1<<s) != 0 }, Step: func(s, e int) int { return tc.next[s] }}
			r := temporal.Check(m, temporal.Options{Depth: -1})
			if r.Verdict != tc.want {
				t.Fatalf("want %s: %+v", tc.want, r)
			}
		})
	}
}
