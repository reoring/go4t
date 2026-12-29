package conformance

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/reoring/go4t/replay"
)

// suggest keeps the inclusion-minimal hitting sets of the contrasts seen so
// far. No contrasts require the empty set; an unexplained contrast yields nil.
// The frontier can be exponential even for a finite vocabulary. The lexical
// order is for reproducibility, not a ranking of cost or likely sufficiency.
func suggest(contrasts []Contrast) [][]string {
	sets := [][]string{{}}
	for _, c := range contrasts {
		differs := func(name string) bool {
			l, left := c.BeforeLeft[name]
			r, right := c.BeforeRight[name]
			return left && right && l != r
		}
		var delta []string
		for name := range c.BeforeLeft {
			if differs(name) {
				delta = append(delta, name)
			}
		}
		if len(delta) == 0 {
			return nil
		}

		var keep, extend [][]string
		for _, set := range sets {
			if slices.ContainsFunc(set, differs) {
				keep = append(keep, set)
			} else {
				extend = append(extend, set)
			}
		}
		// Each miss needs one member of delta. Extensions cannot contain
		// one another: removing delta would make the old misses comparable.
		// Only an already retained set can make an extension redundant.
		sets = keep
		for _, set := range extend {
		facts:
			for _, fact := range delta {
				for _, smaller := range keep {
					if suggestContains(set, fact, smaller) {
						continue facts
					}
				}
				next := make([]string, len(set)+1)
				copy(next, set)
				next[len(set)] = fact
				sets = append(sets, next)
			}
		}
	}
	for _, set := range sets {
		slices.Sort(set)
	}
	slices.SortFunc(sets, slices.Compare[[]string])
	return sets
}

func suggestContains(set []string, extra string, subset []string) bool {
	for _, name := range subset {
		if name != extra && !slices.Contains(set, name) {
			return false
		}
	}
	return true
}

func TestSuggestAgainstBruteForce(t *testing.T) {
	// Every family of differences over three facts, including the empty
	// difference. One-sided true observations would be spurious separators
	// if missing observations were looked up as false.
	names := [...]string{"a", "b", "c"}
	const subsets = 1 << len(names)
	for family := range 1 << subsets {
		var contrasts []Contrast
		for edge := range subsets {
			if family&(1<<edge) == 0 {
				continue
			}
			l, r := map[string]bool{"leftOnly": true}, map[string]bool{"rightOnly": true}
			for i, name := range names {
				l[name], r[name] = false, edge&(1<<i) != 0
			}
			contrasts = append(contrasts, Contrast{BeforeLeft: l, BeforeRight: r})
		}
		hits := func(mask int) bool {
			for edge := range subsets {
				if family&(1<<edge) != 0 && mask&edge == 0 {
					return false
				}
			}
			return true
		}
		var want [][]string
	masks:
		for mask := range subsets {
			if !hits(mask) {
				continue
			}
			var set []string
			for i, name := range names {
				if mask&(1<<i) != 0 {
					if hits(mask &^ (1 << i)) {
						continue masks
					}
					set = append(set, name)
				}
			}
			want = append(want, set)
		}
		slices.SortFunc(want, slices.Compare[[]string])
		for range 2 {
			if got := suggest(contrasts); !slices.EqualFunc(got, want, slices.Equal[[]string]) {
				t.Fatalf("difference family %08b: got %v, want %v", family, got, want)
			}
			slices.Reverse(contrasts)
		}
	}
	t.Logf("%d families in both orders against %d subsets each", 1<<subsets, subsets)
}

// A grant survives restart. Rotation advances generation 1 to 2 once.
// Publish consumes a grant even if refused. Only its atomic commit is an
// external effect in this fixture; there is no transport or cost claim.
type suggestState struct {
	current, grant int
	restarted      bool
}

func suggestFacts(s suggestState) map[string]bool {
	return map[string]bool{"hasGrant": s.grant != 0, "issuedAtTwo": s.grant == 2, "restarted": s.restarted}
}

type suggestReadback struct {
	suggestState
	committed int // target of this command only; zero means no write
}

type suggestReceiver struct {
	suggestReadback
	allowOld bool
}

func (r *suggestReceiver) Reset(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.suggestReadback = suggestReadback{suggestState: suggestState{current: 1}}
	return nil
}

func (r *suggestReceiver) Apply(ctx context.Context, event string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.committed = 0
	switch event {
	case "Grant":
		r.grant = r.current
	case "Rotate":
		r.current = 2
	case "Restart":
		r.restarted = true
	case "Publish":
		if r.grant != 0 && (r.allowOld || r.grant == r.current) {
			r.committed = r.grant
		}
		r.grant = 0
	default:
		return fmt.Errorf("unknown receiver command %q", event)
	}
	return nil
}

func (r *suggestReceiver) Observe(ctx context.Context) (suggestReadback, error) {
	return r.suggestReadback, ctx.Err()
}

type suggestHistory struct {
	path   []string
	before suggestState
	target int // required Publish effect, fixed independently of the receiver and projection
}

type suggestReport struct {
	contrasts                     []Contrast
	edges, commits, wrong, unsafe int
}

// Re-execute rather than testing just the hitting-set condition. A projected
// row and command must determine both the next row and the committed effect.
// Neither determinism nor a refined row can replace the original safety check.
func suggestAudit(t *testing.T, histories []suggestHistory, add []string, allowOld bool) suggestReport {
	t.Helper()
	project := func(s suggestState) int {
		row := s.current
		facts := suggestFacts(s)
		for _, name := range add {
			value, known := facts[name]
			if !known {
				t.Fatalf("unobserved projection fact %q", name)
			}
			row <<= 1
			if value {
				row++
			}
		}
		return row
	}
	ctx := context.Background()
	var receiver replay.Adapter[suggestReadback] = &suggestReceiver{allowOld: allowOld}
	observe := func() suggestReadback {
		v, err := receiver.Observe(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	step := func(event string) suggestReadback {
		if err := receiver.Apply(ctx, event); err != nil {
			t.Fatal(err)
		}
		return observe()
	}
	type edge struct {
		row   int
		event string
	}
	type witness struct {
		history         suggestHistory
		next, committed int
	}
	first := map[edge]witness{}
	var report suggestReport
	for _, h := range histories {
		for _, event := range []string{"Grant", "Rotate", "Restart", "Publish"} {
			if err := receiver.Reset(ctx); err != nil {
				t.Fatal(err)
			}
			pre := observe()
			if pre != (suggestReadback{suggestState: suggestState{current: 1}}) {
				t.Fatalf("unexpected reset: %+v", pre)
			}
			for _, cmd := range h.path {
				pre = step(cmd)
				if pre.committed != 0 {
					t.Fatalf("write during setup %v: %+v", h.path, pre)
				}
			}
			if pre.suggestState != h.before {
				t.Fatalf("%v: got %+v, want %+v", h.path, pre, h.before)
			}
			key := edge{project(pre.suggestState), event}
			want := 0
			if event == "Publish" {
				want = h.target
			}
			post := step(event)
			report.edges++
			if post.committed != want {
				report.wrong++
			}
			if post.committed != 0 {
				report.commits++
				if post.committed != pre.current {
					report.unsafe++
				}
			}
			next := project(post.suggestState)
			prev, seen := first[key]
			if !seen {
				first[key] = witness{h, next, post.committed}
				continue
			}
			if prev.next != next {
				t.Fatalf("%v and %v: inconsistent successor for %+v", prev.history.path, h.path, key)
			}
			if prev.committed != post.committed {
				report.contrasts = append(report.contrasts, Contrast{
					Left: prev.history.path, Right: h.path, Suffix: []string{event},
					BeforeLeft: suggestFacts(prev.history.before), BeforeRight: suggestFacts(pre.suggestState),
					Difference: Difference{Kind: "effect", Field: "committedGeneration", Operation: event},
				})
			}
		}
	}
	t.Logf("facts=%v allowOld=%t: %d edges, %d representative collisions, %d commits, %d wrong effects, %d unsafe",
		add, allowOld, report.edges, len(report.contrasts), report.commits, report.wrong, report.unsafe)
	return report
}

func TestSuggestHistory(t *testing.T) {
	histories := []suggestHistory{
		{nil, suggestState{1, 0, false}, 0},
		{[]string{"Grant", "Restart"}, suggestState{1, 1, true}, 1},
		{[]string{"Grant", "Rotate"}, suggestState{2, 1, false}, 0},
		{[]string{"Rotate", "Grant", "Restart"}, suggestState{2, 2, true}, 2},
		// Held out: restarted too, but with the old grant.
		{[]string{"Grant", "Rotate", "Restart"}, suggestState{2, 1, true}, 0},
		{[]string{"Restart"}, suggestState{1, 0, true}, 0},
		{[]string{"Grant"}, suggestState{1, 1, false}, 1},
		{[]string{"Rotate"}, suggestState{2, 0, false}, 0},
		{[]string{"Rotate", "Restart"}, suggestState{2, 0, true}, 0},
		{[]string{"Rotate", "Grant"}, suggestState{2, 2, false}, 2},
	}
	check := func(scope []suggestHistory, add []string) []Contrast {
		t.Helper()
		r := suggestAudit(t, scope, add, false)
		if r.wrong != 0 || r.unsafe != 0 {
			t.Fatalf("changed publication contract with %v: %+v", add, r)
		}
		return r.contrasts
	}
	sample := histories[:4]
	pairs := check(sample, nil)
	choices := suggest(pairs)
	want := [][]string{{"hasGrant", "issuedAtTwo"}, {"restarted"}}
	if len(pairs) != 2 || !slices.EqualFunc(choices, want, slices.Equal[[]string]) {
		t.Fatalf("sample contrasts %+v: got %v, want %v", pairs, choices, want)
	}
	for _, add := range choices {
		if remaining := check(sample, add); len(remaining) != 0 {
			t.Fatalf("%v did not separate the sample: %+v", add, remaining)
		}
	}
	pair, proxy := choices[0], choices[1]
	held := check(histories[:5], proxy)
	if len(held) != 1 || !slices.Equal(held[0].Left, histories[3].path) || !slices.Equal(held[0].Right, histories[4].path) || held[0].Difference.Operation != "Publish" {
		t.Fatalf("missed held-out restart collision: %+v", held)
	}
	if remaining := check(histories, pair); len(remaining) != 0 {
		t.Fatalf("%v lost a transition distinction: %+v", pair, remaining)
	}
	// The same refinement is deterministic even for a broken receiver.
	// Both old-grant histories must still fail the unchanged target and safety.
	bad := suggestAudit(t, histories, pair, true)
	if len(bad.contrasts) != 0 || bad.wrong != 2 || bad.unsafe != 2 {
		t.Fatalf("old-generation Publish control: %+v", bad)
	}
}
