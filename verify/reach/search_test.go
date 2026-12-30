package reach

import (
	"context"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

func publication(mode string) temporal.Model[string] {
	return temporal.Model[string]{
		Initial: "new", Names: []string{"Tick", "Approve", "Publish", "Disabled"},
		Allowed: func(_ string, i int) bool { return i != 3 },
		Step: func(s string, i int) string {
			switch {
			case i == 3:
				panic("stepped a disallowed event")
			case i == 1 && s == "new":
				return "approved"
			case i == 1 && s == "unsafe":
				return "recovered" // a state change without crediting Approve
			case i == 2 && s == "approved" && mode != "deny":
				return "live"
			case i == 2 && s == "new" && mode == "broken":
				return "unsafe"
			}
			return s
		},
		Taken: func(s string, i int, next string) bool { return i == 0 || s != next && s != "unsafe" },
	}
}

func publications(t *testing.T) *Plan[string] {
	t.Helper()
	is := func(want string) func(string) bool { return func(s string) bool { return s == want } }
	published := func(s string) bool { return s == "live" || s == "unsafe" }
	safe := func(s string) bool { return s != "unsafe" }
	p, err := NewPlan("publication",
		Site[string]{Name: "publish", Kind: Reachable, When: published},
		Site[string]{Name: "safe", Kind: Always, Check: safe},
		Site[string]{Name: "guard", Kind: Always, When: published, Check: safe},
		Site[string]{Name: "optional", Kind: AlwaysOrUnreachable, When: published, Check: safe},
		Site[string]{Name: "success", Kind: Sometimes, Check: is("live")},
		Site[string]{Name: "unsafe", Kind: Unreachable, When: is("unsafe")},
		Site[string]{Name: "recover", Kind: Unreachable, When: is("recovered")},
		Site[string]{Name: "sent", Kind: Occurs, Event: "Publish"},
		Site[string]{Name: "approved", Kind: Occurs, Event: "Approve"},
		Site[string]{Name: "heartbeat", Kind: Occurs, Event: "Tick", When: is("live")},
	)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func expectSite(t *testing.T, r Report, name string, status Status, checks, hits uint64, path []string) {
	t.Helper()
	v := r.Sites[name]
	if v.Status != status || v.Checks != checks || v.Hits != hits || (v.Witness == nil) != (path == nil) ||
		path != nil && (v.Witness.Events == nil || !slices.Equal(v.Witness.Events, path)) {
		t.Fatalf("%s: got %+v witness %+v; want %s %d/%d path %#v", name, v, v.Witness, status, hits, checks, path)
	}
}

func TestReachPublication(t *testing.T) {
	p := publications(t)
	search := func(mode string, states, taken uint64) Report {
		t.Helper()
		r := Search(context.Background(), p, publication(mode), verify.Limits{Depth: -1})
		if r.Traversal != verify.Exhaustive || r.Scope != "publication" || r.States != states || r.Edges != states*3 || r.Taken != taken || r.Success() != (mode == "safe") {
			t.Fatalf("%s: %+v", mode, r)
		}
		return r
	}
	deny := search("deny", 2, 3)
	expectSite(t, deny, "safe", Satisfied, 2, 2, []string{})
	expectSite(t, deny, "guard", Vacuous, 0, 0, nil)
	expectSite(t, deny, "optional", Optional, 0, 0, nil)
	expectSite(t, deny, "success", Violated, 2, 0, nil)
	expectSite(t, deny, "sent", Violated, 2, 0, nil)
	expectSite(t, deny, "publish", Violated, 0, 0, nil)
	expectSite(t, deny, "unsafe", Satisfied, 0, 0, nil)

	good := search("safe", 3, 5)
	live := []string{"Approve", "Publish"}
	expectSite(t, good, "sent", Reached, 3, 1, live)
	expectSite(t, good, "guard", Satisfied, 1, 1, live)
	expectSite(t, good, "optional", Satisfied, 1, 1, live)
	expectSite(t, good, "success", Reached, 3, 1, live)
	expectSite(t, good, "heartbeat", Reached, 1, 1, []string{"Approve", "Publish", "Tick"})

	bad := search("broken", 5, 8)
	unsafe := []string{"Publish"}
	expectSite(t, bad, "safe", Violated, 5, 4, unsafe)
	expectSite(t, bad, "guard", Violated, 2, 1, unsafe)
	expectSite(t, bad, "optional", Violated, 2, 1, unsafe)
	expectSite(t, bad, "unsafe", Violated, 1, 1, unsafe)
	expectSite(t, bad, "approved", Reached, 5, 1, []string{"Approve"})
	expectSite(t, bad, "recover", Violated, 1, 1, []string{"Publish", "Approve"})
	expectSite(t, bad, "success", Reached, 5, 1, live)
}

func TestReachRecheck(t *testing.T) {
	ctx, p, m := context.Background(), publications(t), publication("safe")
	r := Search(ctx, p, m, verify.Limits{Depth: -1})
	w := r.Sites["heartbeat"].Witness
	if w == nil || Recheck(ctx, p, m, "heartbeat", *w) != nil {
		t.Fatalf("could not replay the credited self-loop: %+v", w)
	}
	for _, path := range [][]string{{"Tick"}, {"Approve", "Publish"}, {"Disabled", "Approve", "Publish", "Tick"}, {"Approve", "Publish", "Other", "Tick"}} {
		if Recheck(ctx, p, m, "heartbeat", Witness{Events: path, Hit: true}) == nil {
			t.Fatalf("credited invalid path %v", path)
		}
	}
	m.Taken = func(s string, _ int, next string) bool { return s != next }
	if Recheck(ctx, p, m, "heartbeat", *w) == nil {
		t.Fatal("replayed a now uncredited loop")
	}
	// A model that changes between search and replay must not emit a claim.
	calls := 0
	unstable, err := NewPlan("unstable", Site[int]{Name: "first", Kind: Reachable, When: func(int) bool { calls++; return calls == 1 }})
	if err != nil {
		t.Fatal(err)
	}
	result := Search(ctx, unstable, temporal.Model[int]{Step: func(int, int) int { return 0 }}, verify.Limits{Depth: -1})
	if result.Traversal != verify.Unknown || result.Sites["first"].Witness != nil || result.Sites["first"].Status != Unknown {
		t.Fatalf("unreproduced witness: %+v", result)
	}
}

func TestReachCutoffs(t *testing.T) {
	ctx, p, m := context.Background(), publications(t), publication("broken")
	r := Search(ctx, p, m, verify.Limits{Depth: 1})
	if r.Traversal != verify.Bounded || r.Success() || r.States != 3 || r.Edges != 3 {
		t.Fatalf("wrong frontier: %+v", r)
	}
	expectSite(t, r, "unsafe", Violated, 1, 1, []string{"Publish"})
	expectSite(t, r, "sent", Reached, 1, 1, []string{"Publish"})
	expectSite(t, r, "recover", Bounded, 0, 0, nil)
	expectSite(t, r, "success", Bounded, 3, 0, nil)

	r = Search(ctx, p, m, verify.Limits{Depth: -1, States: 1})
	expectSite(t, r, "safe", Bounded, 1, 1, []string{})
	expectSite(t, r, "approved", Reached, 1, 1, []string{"Approve"})
	expectSite(t, r, "optional", Bounded, 0, 0, nil)
	expectSite(t, r, "unsafe", Bounded, 0, 0, nil)

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	r = Search(canceled, p, m, verify.Limits{Depth: -1})
	if r.Traversal != verify.Bounded || r.States != 0 || r.Reason == "" {
		t.Fatalf("canceled traversal: %+v", r)
	}
	m.Enabled = func(string, int) bool { return false }
	r = Search(ctx, p, m, verify.Limits{Depth: -1})
	if r.Traversal != verify.Unknown || r.Reason == "" {
		t.Fatalf("inconsistent enabled credit: %+v", r)
	}
	expectSite(t, r, "unsafe", Unknown, 1, 1, nil)
	m.Names[0] = "Approve"
	r = Search(ctx, p, m, verify.Limits{Depth: -1})
	if r.Traversal != verify.Unsupported || r.States != 0 {
		t.Fatalf("ambiguous event alphabet: %+v", r)
	}
}
