package reach

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

func TestReachSamples(t *testing.T) {
	active := func(s int) bool { return s != 0 }
	positive := func(s int) bool { return s > 0 }
	sites := []Site[int]{
		{Name: "positive", Kind: Reachable, When: positive},
		{Name: "negative", Kind: Unreachable, When: func(s int) bool { return s < 0 }},
		{Name: "guard", Kind: Always, When: active, Check: positive},
		{Name: "optional", Kind: AlwaysOrUnreachable, When: active, Check: positive},
		{Name: "success", Kind: Sometimes, Check: positive},
		{Name: "sent", Kind: Occurs, Event: "send", When: positive},
	}
	p, err := NewPlan("subject", sites...)
	if err != nil {
		t.Fatal(err)
	}
	miss, hit, bad := p.Sample("deny"), p.Sample("allow"), p.Sample("broken")
	miss.Observe(0)
	if err := miss.Edge(1, "send", false); err != nil {
		t.Fatal(err)
	}
	if err := miss.Edge(1, "other", true); err != nil {
		t.Fatal(err)
	}
	hit.Observe(1)
	if err := hit.Edge(1, "send", true); err != nil {
		t.Fatal(err)
	}
	bad.Observe(-1)
	check := func(runs []*Tracker[int], want ...Status) Report {
		t.Helper()
		r, err := p.Merge(runs...)
		if err != nil || r.Scope != "subject" || len(r.Sites) != len(sites) || r.Traversal != verify.Tested || r.Success() {
			t.Fatalf("sample report: %+v %v", r, err)
		}
		for i, site := range sites {
			v := r.Sites[site.Name]
			if v.Status != want[i] || v.Status == NotObserved && v.Witness != nil {
				t.Fatalf("%s: got %+v; want %s", site.Name, v, want[i])
			}
		}
		return r
	}
	r := check([]*Tracker[int]{miss}, NotObserved, NotObserved, NotObserved, NotObserved, NotObserved, NotObserved)
	if r.States != 1 || r.Sites["guard"].Checks != 0 || r.Sites["sent"].Checks != 1 || r.Sites["sent"].Hits != 0 {
		t.Fatalf("inferred state observation or credited unobserved event: %+v", r)
	}
	r = check([]*Tracker[int]{miss, hit}, Reached, NotObserved, Tested, Tested, Reached, Reached)
	w := r.Sites["sent"].Witness
	if w == nil || w.Run != "allow" || w.Observation != 2 || w.Events != nil {
		t.Fatalf("sample location: %+v", w)
	}
	data, err := json.Marshal(w)
	if err != nil || strings.Contains(string(data), `"events"`) || !strings.Contains(string(data), `"run":"allow"`) {
		t.Fatalf("sample has a graph path or no run: %s %v", data, err)
	}
	w.Run = "edited snapshot"
	r = check([]*Tracker[int]{miss, hit, bad}, Reached, Violated, Violated, Violated, Reached, Reached)
	guard := r.Sites["guard"]
	if r.States != 3 || r.Edges != 3 || r.Taken != 2 || guard.Checks != 2 || guard.Hits != 1 ||
		guard.Witness == nil || guard.Witness.Run != "broken" || guard.Witness.Hit || r.Sites["sent"].Witness.Run != "allow" {
		t.Fatalf("merged report did not retain the failure and original hit: %+v", r)
	}
}

func TestReachScope(t *testing.T) {
	site := Site[int]{Name: "selected", Kind: Reachable}
	for _, sites := range [][]Site[int]{
		nil, {site, site}, {{Kind: Always, Name: "missing check"}},
		{{Name: "missing edge", Kind: Occurs}}, {{Name: "synthetic", Kind: Occurs, Event: temporal.Terminal}},
		{{Name: "wrong selector", Kind: Reachable, Check: func(int) bool { return false }}},
		{{Name: "unknown", Kind: "other"}}, {{Kind: Reachable}},
	} {
		if _, err := NewPlan("scope", sites...); err == nil {
			t.Fatalf("accepted invalid declaration: %+v", sites)
		}
	}
	if _, err := NewPlan(" ", site); err == nil {
		t.Fatal("accepted empty scope")
	}
	makePlan := func(scope string) *Plan[int] {
		t.Helper()
		p, err := NewPlan(scope, site)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := makePlan("A")
	a := p.Sample("one")
	a.Observe(1)
	if a.Edge(0, temporal.Terminal, true) == nil || a.Edge(0, "", false) == nil {
		t.Fatal("accepted a synthetic or empty edge")
	}
	site.When = func(int) bool { return false }
	for _, runs := range [][]*Tracker[int]{nil, {nil}, {a, a}, {a, p.Sample("one")}, {p.Sample("")},
		{a, makePlan("B").Sample("two")}, {a, makePlan("A").Sample("two")}} {
		if _, err := p.Merge(runs...); err == nil {
			t.Fatal("accepted incompatible, unnamed or duplicate runs")
		}
	}
}
