package conformance

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"github.com/reoring/go4t/verify"
)

const (
	casUID = iota
	casRV
	casPatch
)

type casDetail struct {
	changed               [2]bool
	released, lostSibling bool
}

type casAbstract struct{ stale, released bool }

// A replacement can have the same version. Only the detail distinguishes
// the two guards, and the observation doesn't expose either guard.
func casRelation() Refinement[casDetail, casAbstract] {
	read := Mark{Kind: Read, Name: "FreshClosed"}
	patch := Mark{Kind: Effect, Name: "Patch", Stage: "attempt"}
	one, two := uint64(1), uint64(2)
	return Refinement[casDetail, casAbstract]{
		Detail: Model[casDetail]{
			Events:  []string{"ChangeUID", "ChangeRV", "Patch"},
			Allowed: func(d casDetail, cmd int) bool { return !d.released || cmd == casPatch },
			Step: func(d casDetail, cmd int) casDetail {
				if cmd == casPatch {
					d.released = !d.changed[casUID] && !d.changed[casRV]
				} else {
					d.changed[cmd] = true
				}
				return d
			},
			Observe: func(d casDetail) Fields { return Fields{"released": strconv.FormatBool(d.released)} },
			Checkpoints: func(d casDetail, cmd int, _ casDetail) ([]Mark, *uint64) {
				if cmd == casPatch && !d.released {
					return []Mark{read, patch}, &two
				}
				return nil, nil
			},
		},
		Abstract: Model[casAbstract]{
			Events:  []string{"Interfere", "Observe", "Release"},
			Allowed: func(a casAbstract, _ int) bool { return !a.released },
			Step: func(a casAbstract, event int) casAbstract {
				switch event {
				case 0:
					a.stale = true
				case 2:
					a.released = !a.stale
				}
				return a
			},
			Observe: func(a casAbstract) Fields { return Fields{"released": strconv.FormatBool(a.released)} },
			Checkpoints: func(_ casAbstract, event int, _ casAbstract) ([]Mark, *uint64) {
				switch event {
				case 1:
					return []Mark{read}, &one
				case 2:
					return []Mark{patch}, &one
				}
				return nil, nil
			},
		},
		Project: func(d casDetail) casAbstract { return casAbstract{d.changed[casUID] || d.changed[casRV], d.released} },
		Expand: func(a casAbstract, cmd int) []int {
			if a.released {
				return nil
			}
			if cmd == casPatch {
				return []int{1, 2}
			}
			return []int{0}
		},
		SafeDetail:   func(d casDetail) bool { return !d.lostSibling },
		SafeAbstract: func(a casAbstract) bool { return !a.released || !a.stale },
	}
}

func TestRefineCAS(t *testing.T) {
	ctx, base := context.Background(), casRelation()
	// Four UID/RV combinations and one released state with just a retry.
	r := Refine(ctx, base, Limits{States: 5, Edges: 13, Depth: 3, Steps: 16})
	if r.Verdict != verify.Exhaustive || r.States != 5 || r.Projections != 3 || r.Transitions != 13 || r.Stutters != 1 || r.Groups != 4 {
		t.Fatalf("incomplete finite relation: %+v", r)
	}
	for _, limit := range []Limits{{States: 4, Depth: -1}, {Edges: 12, Depth: -1}, {Depth: 2}, {Steps: 15, Depth: -1}} {
		if got := Refine(ctx, base, limit); got.Verdict != verify.Bounded || got.Path != nil {
			t.Errorf("bounds %+v: %+v", limit, got)
		}
	}

	check := func(m Refinement[casDetail, casAbstract], diff Difference, path ...string) {
		t.Helper()
		got := Refine(ctx, m, Limits{Depth: -1})
		if got.Verdict != verify.Counterexample || got.Difference != diff || got.Path == nil || *got.Path == nil || !slices.Equal(*got.Path, path) {
			t.Errorf("want %+v at %v, got %+v", diff, path, got)
		}
	}
	for _, guard := range []int{casUID, casRV} {
		m := base
		m.Detail.Step = func(d casDetail, cmd int) casDetail {
			if cmd == casPatch {
				d.released = !d.changed[1-guard]
				return d
			}
			return base.Detail.Step(d, cmd)
		}
		check(m, Difference{Kind: "PROJECTION_MISMATCH", Operation: "Patch"}, m.Detail.Events[guard], "Patch")
	}
	m := base
	m.Project = func(casDetail) casAbstract { return casAbstract{stale: true} }
	check(m, Difference{Kind: "PROJECTION_MISMATCH", Operation: "initial"})
	m = base
	m.Detail.Step = func(d casDetail, cmd int) casDetail {
		d = base.Detail.Step(d, cmd)
		d.lostSibling = d.released
		return d
	}
	check(m, Difference{Kind: "SAFETY_REFLECTION", Operation: "Patch"}, "Patch")
	m = base
	m.Detail.Checkpoints = func(d casDetail, cmd int, next casDetail) ([]Mark, *uint64) {
		if d.released {
			return []Mark{{Kind: Effect, Name: "Patch"}}, nil
		}
		return base.Detail.Checkpoints(d, cmd, next)
	}
	check(m, Difference{Kind: "UNEXPECTED_EFFECT", Operation: "Patch"}, "Patch", "Patch")
	m.Detail.Checkpoints = func(d casDetail, cmd int, next casDetail) ([]Mark, *uint64) {
		marks, calls := base.Detail.Checkpoints(d, cmd, next)
		slices.Reverse(marks)
		return marks, calls
	}
	check(m, Difference{Kind: "ORDER_MISMATCH", Operation: "FreshClosed"}, "Patch")
	m.Detail.Checkpoints = func(d casDetail, cmd int, next casDetail) ([]Mark, *uint64) {
		marks, calls := base.Detail.Checkpoints(d, cmd, next)
		if calls != nil {
			extra := *calls + 1
			return marks, &extra
		}
		return marks, calls
	}
	check(m, Difference{Kind: "COST_REGRESSION", Field: "calls"}, "Patch")
}

func TestRefineInvalidReference(t *testing.T) {
	m := casRelation()
	m.Detail.Step = func(d casDetail, _ int) casDetail {
		t.Fatal("executed detail before validating expansion")
		return d
	}
	m.Expand = func(casAbstract, int) []int { return []int{2, 1} } // Release disables Observe
	if got := Refine(context.Background(), m, Limits{Depth: -1}); got.Verdict != verify.Unsupported {
		t.Fatalf("disabled expansion: %+v", got)
	}
	m.Abstract.Allowed = nil
	m.Abstract.Step = func(_ casAbstract, event int) casAbstract {
		return casAbstract{stale: event == 2, released: event == 2}
	}
	if got := Refine(context.Background(), m, Limits{Depth: -1}); got.Verdict != verify.Unknown || got.Path != nil {
		t.Fatalf("unsafe intermediate state: %+v", got)
	}
}

func TestRefineRequiresSameFailingPrefix(t *testing.T) {
	base := casRelation()
	m := base
	// An impure callback moves the same failure from the retry to the
	// original patch on replay. Both endpoints and differences coincide.
	retrying := false
	m.Detail.Checkpoints = func(d casDetail, cmd int, next casDetail) ([]Mark, *uint64) {
		marks, cost := base.Detail.Checkpoints(d, cmd, next)
		retrying = retrying || d.released
		if retrying {
			marks = append(marks, Mark{Kind: Effect, Name: "Duplicate"})
		}
		return marks, cost
	}
	if got := Refine(context.Background(), m, Limits{Depth: -1}); got.Verdict != verify.Unknown || got.Path != nil {
		t.Fatalf("unconfirmed counterexample: %+v", got)
	}
}
