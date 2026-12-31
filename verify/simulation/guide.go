package simulation

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/guidance"
)

// Goal observes a state without changing the schedule or the safety oracle.
// Supply a stable name and exactly one pure function. A target is counted at
// most once per trial, even when it remains true across several transitions.
type Goal[S any] struct {
	Name     string
	Target   func(S) bool
	Maximize func(S) int64
	Minimize func(S) int64
}

// GuideOptions pins one campaign. Seed+i is used for zero-based trial i.
// CorpusLimit bounds retained parents, not the number of distinct records.
type GuideOptions struct {
	Subject, Protocol   string
	Seed                uint64
	Trials, CorpusLimit int
}

// GuideTrial records one independent execution, including an invariant
// violation if any. Operational errors and schedule limits are not failures
// of the invariant: return them as errors instead.
type GuideTrial[T any] struct {
	Ticks    []Tick
	Observed T
	Failed   bool
}

// GuideStats separates attempted draws from independently confirmed runs.
// SelectedTrial is one-based; the extrema need not belong to that trial.
type GuideStats struct {
	Fresh         int              `json:"fresh"`
	Branched      int              `json:"branched"`
	Confirmed     int              `json:"confirmed"`
	SelectedTrial int              `json:"selected_trial"`
	Hits          map[string]int   `json:"hits,omitempty"`
	Max           map[string]int64 `json:"max,omitempty"`
	Min           map[string]int64 `json:"min,omitempty"`
}

// GuideResult keeps just one confirmed schedule and its own measurements.
// On error Stats covers only the completed work, never a passing campaign.
type GuideResult[T any] struct {
	Stats    GuideStats
	Witness  decision.Witness
	Selected GuideTrial[T]
	Feedback guidance.Feedback
}

// Guide explores fresh schedules and branches from retained decisions. Run
// the scheduler on fresh actors in trial, calling observe once on the initial
// state and once after each entered action (including the failing one). Return
// owned observations; equal must compare them independently of the goals.
// Only the schedule is replayed. Both draws and branches require a fresh
// strict confirmation before credit. Stop on the first confirmed violation.
// Completing the requested sample is not an exhaustive search.
func Guide[S, T any](ctx context.Context, o GuideOptions, goals []Goal[S], trial func(*decision.Tape, func(S)) (GuideTrial[T], error), equal func(T, T) bool) (GuideResult[T], error) {
	var result GuideResult[T]
	if ctx == nil || trial == nil || equal == nil || o.Trials < 1 || o.CorpusLimit < 1 || len(goals) == 0 {
		return result, errors.New("simulation: expected context, trial, equality, goals and positive trial and corpus limits")
	}
	if strings.TrimSpace(o.Subject) == "" || strings.TrimSpace(o.Protocol) == "" {
		return result, decision.ErrDrift
	}
	stats := &result.Stats
	if err := prepareGoals(goals, stats); err != nil {
		return result, err
	}
	corpus := guidance.NewCorpus(o.Subject, o.Protocol, o.CorpusLimit)
	scores, replay := make([]int64, len(goals)), make([]int64, len(goals))
	var feedback guidance.Feedback
	for i := range o.Trials {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		seed := o.Seed + uint64(i)
		var first GuideTrial[T]
		generated := false
		run := func(t *decision.Tape) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			values := scores
			if generated {
				values = replay
			}
			observed := 0
			got, err := trial(t, func(state S) {
				measureGoals(goals, values, state, observed == 0)
				observed++
			})
			end := t.Finish()
			if err != nil {
				return err
			}
			if end != nil {
				return end
			}
			if observed != len(got.Ticks)+1 {
				return errors.New("simulation: expected the initial state and one observation per entered action")
			}
			if !generated {
				first, generated = got, true
			} else if first.Failed != got.Failed || !slices.Equal(first.Ticks, got.Ticks) || !slices.Equal(scores, replay) || !equal(first.Observed, got.Observed) {
				return ErrNondeterministic
			}
			return ctx.Err()
		}
		w := decision.Witness{Subject: o.Subject, Protocol: o.Protocol}
		choices, err := drawSchedule(seed, i, corpus, result.Witness, stats, run)
		if err != nil {
			return result, err
		}
		w.Choices = choices
		recordGoals(goals, scores, stats, &feedback)
		improved, err := corpus.Offer(guidance.Example{Witness: w, Feedback: feedback})
		if err != nil {
			return result, err
		}
		stats.Confirmed++
		// Never let an interesting safe schedule displace a violation. Among
		// safe schedules prefer simultaneous targets, then new records.
		if first.Failed || i == 0 || len(feedback.Sites) > len(result.Feedback.Sites) || improved && len(feedback.Sites) == len(result.Feedback.Sites) {
			result.Selected, result.Witness = first, w
			result.Feedback, feedback = feedback, result.Feedback
			stats.SelectedTrial = i + 1
		}
		if first.Failed {
			break
		}
	}
	return result, nil
}

func drawSchedule(seed uint64, i int, corpus *guidance.Corpus, baseline decision.Witness, stats *GuideStats, run func(*decision.Tape) error) ([]decision.Choice, error) {
	if i%4 != 0 {
		parent, ok := corpus.Next()
		if !ok {
			// A target-only plan may not have observed any hit yet. Branch
			// from the first confirmed schedule without inventing a hit.
			parent = baseline
		}
		if at, alt := scheduleAlternative(seed, parent.Choices); at >= 0 {
			stats.Branched++
			return decision.Branch(seed, parent.Choices, at, alt, run)
		}
	}
	stats.Fresh++
	tape := decision.Generate(seed, nil)
	if err := run(tape); err != nil {
		return nil, err
	}
	choices := tape.Entries()
	return choices, run(decision.Strict(choices))
}

// Sample a tie, not an arbitrary tape offset. A different ready action can
// change every later set of choices, or remove the suffix altogether.
func scheduleAlternative(seed uint64, choices []decision.Choice) (int, int) {
	rng := rand.New(rand.NewPCG(seed, 1))
	at, ties := -1, 0
	for i, choice := range choices {
		if len(choice.Options) > 1 {
			ties++
			if rng.IntN(ties) == 0 {
				at = i
			}
		}
	}
	if at < 0 {
		return -1, 0
	}
	alt := rng.IntN(len(choices[at].Options) - 1)
	if alt >= int(choices[at].Value) {
		alt++
	}
	return at, alt
}

func prepareGoals[S any](goals []Goal[S], stats *GuideStats) error {
	stats.Hits = make(map[string]int)
	stats.Max, stats.Min = make(map[string]int64), make(map[string]int64)
	for _, g := range goals {
		if strings.TrimSpace(g.Name) == "" {
			return errors.New("simulation: expected a named goal")
		}
		var duplicate bool
		switch {
		case g.Target != nil && g.Maximize == nil && g.Minimize == nil:
			_, duplicate = stats.Hits[g.Name]
			stats.Hits[g.Name] = 0
		case g.Maximize != nil && g.Target == nil && g.Minimize == nil:
			_, duplicate = stats.Max[g.Name]
			stats.Max[g.Name] = 0
		case g.Minimize != nil && g.Target == nil && g.Maximize == nil:
			_, duplicate = stats.Min[g.Name]
			stats.Min[g.Name] = 0
		default:
			return fmt.Errorf("simulation: expected exactly one function for goal %q", g.Name)
		}
		if duplicate {
			return fmt.Errorf("simulation: duplicate goal %q", g.Name)
		}
	}
	// There is no score before the first confirmed trial, not even zero.
	clear(stats.Max)
	clear(stats.Min)
	return nil
}

func measureGoals[S any](goals []Goal[S], values []int64, state S, initial bool) {
	for i, g := range goals {
		switch {
		case g.Target != nil:
			if initial {
				values[i] = 0
			}
			if g.Target(state) {
				values[i] = 1
			}
		case g.Maximize != nil:
			if score := g.Maximize(state); initial || score > values[i] {
				values[i] = score
			}
		case g.Minimize != nil:
			if score := g.Minimize(state); initial || score < values[i] {
				values[i] = score
			}
		}
	}
}

// Reuse the scratch feedback between trials. Every declared extremum gets a
// new value; only the set of activated targets varies from run to run.
func recordGoals[S any](goals []Goal[S], values []int64, stats *GuideStats, f *guidance.Feedback) {
	f.Sites = f.Sites[:0]
	for i, g := range goals {
		v := values[i]
		switch {
		case g.Target != nil:
			if v != 0 {
				stats.Hits[g.Name]++
				f.Sites = append(f.Sites, g.Name)
			}
		case g.Maximize != nil:
			if f.Max == nil {
				f.Max = make(map[string]int64)
			}
			f.Max[g.Name] = v
			if old, ok := stats.Max[g.Name]; !ok || v > old {
				stats.Max[g.Name] = v
			}
		case g.Minimize != nil:
			if f.Min == nil {
				f.Min = make(map[string]int64)
			}
			f.Min[g.Name] = v
			if old, ok := stats.Min[g.Name]; !ok || v < old {
				stats.Min[g.Name] = v
			}
		}
	}
}
