package temporal

import (
	"context"
	"errors"
	"fmt"
	"math/bits"
	"reflect"
	"testing"

	"github.com/reoring/go4t/verify"
)

// At the trigger, choose a two-state ring or finish immediately. Each
// mask lists the exits to the goal at that vertex. The only way to avoid
// the goal forever is to take Tick on both halves of a chosen ring.
func synthesisRings(exits ...[2]uint64) (Model[int], actions, oracle) {
	const tick = 3
	a := actions{names: []string{"Zed", "Beta", "Alpha", "Tick"}, bits: []uint64{1, 2, 4, 8}}
	m := Model[int]{
		Names:   a.names,
		Trigger: func(s int) bool { return s == 0 },
		Goal:    func(s int) bool { return s == 1 },
		Allowed: func(s, e int) bool {
			if s == 0 {
				return e >= tick
			}
			return s != 1 && (e == tick || e < tick && exits[s/2-1][s%2]&bit(e) != 0)
		},
		Step: func(s, e int) int {
			if e > tick {
				return 2 * (e - tick)
			}
			if s != 0 && e == tick {
				return s ^ 1
			}
			return 1
		},
	}
	var loops []Lasso
	for i := range exits {
		branch := fmt.Sprintf("Ring%d", i)
		m.Names = append(m.Names, branch)
		a.bits = append(a.bits, 0)
		loops = append(loops, Lasso{Prefix: []string{branch}, Loop: []string{"Tick", "Tick"}})
	}
	return m, a, func(f fairness) (*Witness, error) {
		for _, l := range loops {
			if w, err := replay(context.Background(), m, a, f, l); w != nil || err != nil {
				return w, err
			}
		}
		return nil, nil
	}
}

func TestSynthesizeReplayedRings(t *testing.T) {
	z, b, a, tick := bit(0), bit(1), bit(2), bit(3)
	for _, tc := range []struct {
		name       string
		exits      [][2]uint64
		candidates uint64
		want       fairness
		impossible bool
	}{
		{"unconditional", nil, z, fairness{}, false},
		// Either WF(Zed, Beta) or SF(Alpha) suffices; prefer the continuous exits.
		{"incomparable", [][2]uint64{{z | a, z}, {b | a, b}}, z | b | a, fairness{weak: z | b}, false},
		{"raise weak to strong", [][2]uint64{{a, a}, {a, 0}}, z | a, fairness{strong: a}, false},
		{"reduce strong to weak", [][2]uint64{{z | a, 0}, {z, z}, {a, 0}}, z | a, fairness{weak: z, strong: a}, false},
		{"drop both ranks", [][2]uint64{{z | a, 0}, {a, 0}}, z | a, fairness{strong: a}, false},
		// Tick earns credit and Beta is tracked but outside the candidate set.
		{"fair at maximum", [][2]uint64{{z, z}, {b, b}}, z | a | tick, fairness{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, actions, check := synthesisRings(tc.exits...)
			closed := make(map[fairness]bool)
			got, err := synthesize(context.Background(), actions, tc.candidates, func(f fairness) (*Witness, error) {
				if _, seen := closed[f]; seen || f.weak&f.strong != 0 || (f.weak|f.strong)&^tc.candidates != 0 {
					t.Fatalf("redundant or invalid query: %+v", f)
				}
				w, err := check(f)
				closed[f] = w == nil && err == nil
				return w, err
			})
			if err != nil {
				t.Fatal(err)
			}
			if got.Queries != len(closed) || got.Queries > 4*bits.OnesCount64(tc.candidates)+1 {
				t.Fatalf("reported %d queries, observed %d", got.Queries, len(closed))
			}
			confirm := func(f fairness, w Witness) {
				t.Helper()
				again, err := replay(context.Background(), m, actions, f, w.Lasso)
				if err != nil || !reflect.DeepEqual(again, &w) {
					t.Fatalf("invalid witness for %+v: %+v, replay %+v: %v", f, w, again, err)
				}
			}
			active := tc.want.weak | tc.want.strong
			if !reflect.DeepEqual(got.Fairness, actions.labels(tc.want)) || len(got.Weakened) != bits.OnesCount64(active) {
				t.Fatalf("expected %+v with one witness per action, got %+v", tc.want, got)
			}
			if tc.impossible {
				if got.Verdict != verify.Counterexample || got.Reason != "UNAVOIDABLE_FAIR_LOOP" || got.Minimal || got.Impossible == nil {
					t.Fatalf("missing obstruction: %+v", got)
				}
				confirm(fairness{strong: tc.candidates}, *got.Impossible)
				return
			}
			if got.Verdict != verify.Exhaustive || !got.Minimal || got.Impossible != nil || !closed[tc.want] {
				t.Fatalf("expected a checked minimal answer, got %+v, queries %v", got, closed)
			}
			for _, step := range got.Weakened {
				i := bits.TrailingZeros64(active)
				active &= active - 1
				trial, to := tc.want, "none"
				if trial.strong&bit(i) != 0 {
					trial.strong &^= bit(i)
					trial.weak |= bit(i)
					to = "weak"
				} else {
					trial.weak &^= bit(i)
				}
				if step.Action != actions.names[i] || step.To != to {
					t.Fatalf("expected %s -> %s, got %+v", actions.names[i], to, step)
				}
				confirm(trial, step.Witness)
			}
		})
	}
}

func TestSynthesizeInterrupted(t *testing.T) {
	_, a, check := synthesisRings([2]uint64{5, 0}, [2]uint64{4, 0})
	for _, tc := range []struct {
		name string
		stop fairness
		err  error
	}{
		{"growth", fairness{strong: 1}, errInvalid},
		{"weakening", fairness{weak: 1, strong: 4}, errLimit},
		{"canceled at closure", fairness{strong: 5}, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			got, err := synthesize(ctx, a, 5, func(f fairness) (*Witness, error) {
				w, err := check(f)
				if f == tc.stop {
					if tc.err != context.Canceled {
						return w, tc.err
					}
					cancel()
				}
				return w, err
			})
			if got != nil || !errors.Is(err, tc.err) {
				t.Fatalf("expected no claim and %v, got %+v, %v", tc.err, got, err)
			}
		})
	}
}
