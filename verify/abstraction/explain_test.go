package abstraction

import (
	"context"
	"reflect"
	"strconv"
	"testing"

	c "github.com/reoring/go4t/verify/conformance"
)

func TestExplainAttemptsDisambiguateRejection(t *testing.T) {
	type state struct{ Ready, X, Y bool }
	p := Plan{
		Effects: []string{"Start", "Fail"}, Reads: []string{"Start"},
		Explain: []ExplanationRequest{{Event: "Try", Attempt: "Start", Reject: "Fail"}},
	}
	m := Model[state]{
		Events: []string{"Open", "FlipX", "FlipY", "Try"},
		Label:  func(state) StateLabel { return StateLabel{} },
		Step: func(s state, event int) state {
			switch event {
			case 0:
				s.Ready = !s.Ready
			case 1:
				s.X = !s.X
			case 2:
				s.Y = !s.Y
			}
			return s
		},
		Output: func(s state, event int, _ state) TransitionOutput {
			if event != 3 || !s.Ready {
				return TransitionOutput{}
			}
			out := TransitionOutput{Marks: []c.Mark{{Kind: c.Read, Name: "Start"}}}
			if !s.X || !s.Y {
				out.Marks = append(out.Marks, c.Mark{Kind: c.Effect, Name: "Fail"})
			}
			return out
		},
		Facts: func(s state) c.Fields {
			// The alphabetically earlier guard predicts all rejections with
			// the same condition, but predicts an attempt on one extra row.
			return c.Fields{"maybe": strconv.FormatBool(s.Ready || s.X && s.Y), "ready": strconv.FormatBool(s.Ready),
				"x": strconv.FormatBool(s.X), "y": strconv.FormatBool(s.Y)}
		},
	}
	run := func(limit int) Result {
		t.Helper()
		r := Build(context.Background(), m, p, Limits{Depth: -1, Predicates: limit})
		if r.Artifact == nil || r.Diagnostics == nil || len(r.Diagnostics.Guards) != 1 {
			t.Fatalf("missing checked diagnostics: %+v", r)
		}
		return r
	}
	full := run(0)
	want := Guard{ExplanationRequest: p.Explain[0], Status: "MATCH", Guard: "ready", Condition: "!x || !y", Checked: 8, UnguardedErrors: 3}
	if got := full.Diagnostics.Guards[0]; got != want {
		t.Fatalf("guard = %+v, want %+v", got, want)
	}
	if d := run(full.Diagnostics.Candidates).Diagnostics; d.Bounded || d.Guards[0] != want {
		t.Fatalf("exact candidate budget should suffice: %+v", d)
	}
	limited := run(1)
	if d := limited.Diagnostics; !d.Bounded || d.Candidates != 1 || d.Guards[0].Status != "BOUNDED" || !reflect.DeepEqual(limited.Artifact, full.Artifact) {
		t.Fatalf("candidate cut affected model or claimed a fit: %+v", d)
	}
	facts := m.Facts
	m.Facts = func(s state) c.Fields { f := facts(s); delete(f, "y"); return f }
	restricted := run(0)
	if d := restricted.Diagnostics; d.Bounded || d.Guards[0].Status != "NO_MATCH" || !reflect.DeepEqual(restricted.Artifact, full.Artifact) {
		t.Fatalf("missing vocabulary affected model or claimed a fit: %+v", d)
	}
	m.Facts = facts
	output := m.Output
	m.Output = func(s state, event int, next state) TransitionOutput {
		if event == 3 && !s.Ready {
			return TransitionOutput{Marks: []c.Mark{{Kind: c.Effect, Name: "Fail"}}}
		}
		return output(s, event, next)
	}
	if got := run(0).Diagnostics.Guards[0]; got.Status != "NO_MATCH" {
		t.Fatalf("accepted rejection without attempt: %+v", got)
	}
}

func TestExplainNamedPredicateChecksWholeFiber(t *testing.T) {
	type state struct{ Light, Extra bool }
	m := Model[state]{
		Events: []string{"Switch", "Touch"},
		Label:  func(s state) StateLabel { return StateLabel{Safety: []bool{s.Light}} },
		Step: func(s state, event int) state {
			if event == 0 {
				s.Light = !s.Light
			} else {
				s.Extra = !s.Extra
			}
			return s
		},
		Predicate: func(s state, name string) bool {
			if name == "partial" {
				return s.Light != s.Extra
			}
			return !s.Light
		},
	}
	p := Plan{Predicates: []string{"partial", "dark"}}
	r := Build(context.Background(), m, p, Limits{Depth: -1})
	if r.Diagnostics == nil || len(r.Diagnostics.Fits) != 1 {
		t.Fatalf("missing predicate fit: %+v", r)
	}
	fit := r.Diagnostics.Fits[0]
	if fit.Expression != "dark(s)" && fit.Expression != "!dark(s)" {
		t.Fatalf("accepted a representative-only fit: %+v", fit)
	}
}

func TestExplainSignedBooleanFits(t *testing.T) {
	for _, tc := range []struct {
		expr  string
		check func(x, y bool) bool
	}{
		{"x && !y", func(x, y bool) bool { return x && !y }},
		{"x == !y", func(x, y bool) bool { return x != y }},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			type state struct{ X, Y bool }
			m := Model[state]{
				Initial: state{true, false}, Events: []string{"X", "Y"},
				Label: func(s state) StateLabel { return StateLabel{Safety: []bool{tc.check(s.X, s.Y)}} },
				Step: func(s state, event int) state {
					if event == 0 {
						s.X = !s.X
					} else {
						s.Y = !s.Y
					}
					return s
				},
				Facts: func(s state) c.Fields {
					return c.Fields{"x": strconv.FormatBool(s.X), "y": strconv.FormatBool(s.Y)}
				},
			}
			r := Build(context.Background(), m, Plan{Auto: true}, Limits{Depth: -1})
			if r.Diagnostics == nil {
				t.Fatalf("missing diagnostics: %+v", r)
			}
			for _, fit := range r.Diagnostics.Fits {
				if r.Artifact.Certificate.Tests[fit.Test].Kind == "state" && fit.Expression == tc.expr {
					return
				}
			}
			t.Fatalf("no fit for %s: %+v", tc.expr, r.Diagnostics.Fits)
		})
	}
}

func TestExplainCancellationDoesNotPublishPartialFits(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := Model[bool]{
		Events:    []string{"Flip"},
		Step:      func(s bool, _ int) bool { return !s },
		Label:     func(s bool) StateLabel { return StateLabel{Safety: []bool{s}} },
		Predicate: func(s bool, _ string) bool { cancel(); return s },
	}
	r := Build(ctx, m, Plan{Predicates: []string{"light"}}, Limits{Depth: -1})
	if r.Artifact != nil || r.Diagnostics != nil || r.Reason != context.Canceled.Error() {
		t.Fatalf("expected cancellation, no partial model: %+v", r)
	}
}

func TestExplainEnumFieldEqualityRequiresSameMirrorType(t *testing.T) {
	type color string
	type unrelated string
	type inner struct{ Shade color }
	type state struct {
		Left  inner
		Other unrelated
		Right color
	}
	colors := []color{"Red", "Green", "Blue"}
	m := Model[state]{
		Initial: state{inner{"Red"}, "Red", "Red"}, Events: []string{"Red", "Green", "Blue", "Swap"},
		Label: func(s state) StateLabel { return StateLabel{Safety: []bool{s.Left.Shade == s.Right}} },
		Step: func(s state, event int) state {
			if event < len(colors) {
				s.Right = colors[event]
			} else {
				s.Right, s.Left.Shade = s.Left.Shade, s.Right
			}
			s.Other = unrelated(s.Right)
			return s
		},
		Facts: func(s state) c.Fields {
			return c.Fields{"left.shade": string(s.Left.Shade), "other": string(s.Other), "right": string(s.Right)}
		},
	}
	r := Build(context.Background(), m, Plan{Auto: true}, Limits{Depth: -1})
	if r.Diagnostics == nil {
		t.Fatalf("missing diagnostics: %+v", r)
	}
	for _, fit := range r.Diagnostics.Fits {
		test := r.Artifact.Certificate.Tests[fit.Test]
		if test.Kind != "state" {
			continue
		}
		want := "left.shade == right"
		if !test.Label.Safety[0] {
			want = "left.shade != right"
		}
		if fit.Expression != want {
			t.Fatalf("cross-type expression %q, want %q", fit.Expression, want)
		}
		return
	}
	t.Fatalf("missing same-type equality: %+v", r.Diagnostics.Fits)
}

func TestExplainAllowedAndInverseImage(t *testing.T) {
	m := Model[int]{
		Events:  []string{"Advance", "Send"},
		Label:   func(int) StateLabel { return StateLabel{} },
		Allowed: func(s, event int) bool { return event == 0 || s == 2 },
		Step: func(s, event int) int {
			if event == 0 {
				return (s + 1) % 3
			}
			return s
		},
		Facts: func(s int) c.Fields { return c.Fields{"state": []string{"Idle", "Busy", "Done"}[s]} },
	}
	r := Build(context.Background(), m, Plan{Auto: true}, Limits{Depth: -1})
	if r.Diagnostics == nil || len(r.Diagnostics.Fits) != 2 {
		t.Fatalf("missing allowedness or preimage: %+v", r)
	}
	for _, fit := range r.Diagnostics.Fits {
		kind := r.Artifact.Certificate.Tests[fit.Test].Kind
		want := map[string]string{"allowed": "state == Done", "pre": "state == Busy"}[kind]
		if fit.Expression != want {
			t.Fatalf("%s fit = %q, want %q", kind, fit.Expression, want)
		}
	}
}
