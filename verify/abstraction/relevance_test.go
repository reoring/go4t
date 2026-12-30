package abstraction

import (
	"context"
	"slices"
	"strconv"
	"testing"

	c "github.com/reoring/go4t/verify/conformance"
)

func TestRelevanceDependsOnReachableContext(t *testing.T) {
	type state struct {
		Mode    string
		Expired bool
	}
	choices := []state{{"Cold", false}, {"Cold", true}, {"Hot", false}, {"Hot", true}}
	m := Model[state]{
		Initial: state{"Idle", false},
		Events:  []string{"Cold", "ColdOld", "Hot", "HotOld", "Queue", "Check"},
		Label:   func(state) StateLabel { return StateLabel{} },
		Step: func(s state, event int) state {
			if event < len(choices) {
				return choices[event]
			}
			if event == 4 && s.Mode == "Hot" && s.Expired {
				return state{"Queued", false}
			}
			return s
		},
		Output: func(s state, event int, _ state) TransitionOutput {
			if event == 5 && s.Mode == "Queued" {
				return TransitionOutput{Marks: []c.Mark{{Kind: c.Effect, Name: "Reject"}}}
			}
			return TransitionOutput{}
		},
		Facts: func(s state) c.Fields { return c.Fields{"mode": s.Mode, "expired": strconv.FormatBool(s.Expired)} },
	}
	r := Build(context.Background(), m, Plan{Auto: true}, Limits{Depth: -1})
	if r.Diagnostics == nil {
		t.Fatalf("missing diagnostics: %+v", r)
	}
	want := map[string]Relevance{
		"":               {Pairs: 2, Split: 1, Status: "RELEVANT", Witness: []string{"Queue", "Check"}},
		"mode == Hot":    {Pairs: 1, Split: 1, Status: "RELEVANT", Witness: []string{"Queue", "Check"}},
		"mode == Cold":   {Pairs: 1, Status: "IRRELEVANT_ON_REACHABLE_PAIRS"},
		"mode == Idle":   {Status: "NO_COMPARABLE_PAIR"},
		"mode == Queued": {Status: "NO_COMPARABLE_PAIR"},
	}
	for _, got := range r.Diagnostics.Fields {
		if got.Field != "expired" {
			continue
		}
		w, ok := want[got.Context]
		if !ok || got.Pairs != w.Pairs || got.Split != w.Split || got.Status != w.Status || !slices.Equal(got.Witness, w.Witness) {
			t.Fatalf("unexpected contrast %+v, want %+v", got, w)
		}
		delete(want, got.Context)
	}
	if len(want) != 0 {
		t.Fatalf("missing contexts: %+v", want)
	}
	for _, fit := range r.Diagnostics.Fits {
		if r.Artifact.Certificate.Tests[fit.Test].Kind == "output" && (fit.Expression == "mode == Queued" || fit.Expression == "mode != Queued") {
			return
		}
	}
	t.Fatalf("missing output predicate fit: %+v", r.Diagnostics.Fits)
}

func TestRelevanceCountsDistinctValuesNotDuplicateFacts(t *testing.T) {
	// Several detail rows have identical facts. Of 15 unordered pairs,
	// four have equal facts. Of the remaining eleven, six have different labels.
	values := []string{"Red", "Red", "Blue", "Blue", "Blue", "Green"}
	labels := []bool{false, true, false, true, true, false}
	m := Model[int]{
		Events: []string{"A", "B", "C", "D", "E", "F"},
		Step:   func(_, event int) int { return event },
		Label:  func(i int) StateLabel { return StateLabel{Safety: []bool{labels[i]}} },
		Facts:  func(i int) c.Fields { return c.Fields{"color": values[i]} },
	}
	r := Build(context.Background(), m, Plan{Auto: true}, Limits{Depth: -1})
	if r.Diagnostics == nil || len(r.Diagnostics.Fields) != 1 {
		t.Fatalf("missing field report: %+v", r)
	}
	got := r.Diagnostics.Fields[0]
	if got.Pairs != 11 || got.Split != 6 || got.Status != "RELEVANT" || len(got.Witness) != 0 || len(r.Diagnostics.Fits) != 0 {
		t.Fatalf("incorrect pair counts or spurious fit: %+v", r.Diagnostics)
	}
}
