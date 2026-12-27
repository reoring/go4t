package freshness

import (
	"slices"
	"strings"
	"testing"
)

const clockPolicy = `package gate
type World = World{now: Int, deadline: Int} deriving Eq, Debug
func due(w World) Bool { w.now >= w.deadline }
func timePasses(old World, next World) Bool {
  next.now >= old.now && next.deadline == old.deadline
}
`

func TestFreshnessBindings(t *testing.T) {
	source := clockPolicy + `func valid(w World) Bool { w.deadline >= 0 }
func text() String { "//go4t:pure Gate.Open" }
// example: //go4t:stable due under timePasses
// go4t:observe drainDue due Gate.Now
//go4t:observe deadlineValid valid Gate.Now
//go4t:observe Gate.Due due
//go4t:interfere Gate.ObserveWakeRequest timePasses
//go4t:require Gate.Open !due
//go4t:interfere Gate.Open timePasses
//go4t:require Gate.Open valid
//go4t:interfere Gate.Drain timePasses
//go4t:require Gate.Drain due
//go4t:pure logDecision`
	p, err := Parse(strings.ReplaceAll(source, "\n", "\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Stable) != 0 || p.Pure["Gate.Open"] || !p.Pure["logDecision"] {
		t.Fatalf("non-directive text changed the policy: %+v", p)
	}
	if p.Observe["drainDue"] != (Observation{Fact: "due", Clock: "Gate.Now"}) || p.Observe["Gate.Due"] != (Observation{Fact: "due"}) {
		t.Fatalf("wrong observation point: %+v", p.Observe)
	}
	if !slices.Equal(p.Require["Gate.Open"], []Fact{{Name: "due", Negated: true}, {Name: "valid"}}) ||
		!slices.Equal(p.Require["Gate.Drain"], []Fact{{Name: "due"}}) ||
		p.Interfere["Gate.Open"] != "timePasses" || p.Interfere["Gate.Drain"] != "timePasses" || p.Interfere["Gate.ObserveWakeRequest"] != "timePasses" {
		t.Fatalf("requirements and effects must coexist: %+v", p.Bindings)
	}
}

func TestFreshnessRejectsInvalidDirectives(t *testing.T) {
	for _, text := range []string{
		"", "unknown f", " pure f", "stable due", "stable due over timePasses", "stable due under timePasses extra",
		"stable !!due under timePasses", "stable due under due", "stable timePasses under timePasses",
		"stable due under timePasses\n//go4t:stable due under timePasses",
		"observe f", "observe f !due", "observe f due Clock.Now extra", "observe f due f",
		"observe f missing", "observe f due a.b.c", "interfere f missing", "interfere f due",
		"require f !", "require f missing", "require f due extra", "pure f extra", "pure _", "pure func",
		"pure Gate.", "pure .Open", "pure (*Gate).Open", "require f() due", "require f due(w)",
		"pure f\n//go4t:pure f", "observe f due\n//go4t:observe f due",
		"require f due\n//go4t:require f due", "require f due\n//go4t:require f !due",
		"interfere f timePasses\n//go4t:interfere f timePasses",
		"observe f due\n//go4t:interfere f timePasses", "require f due\n//go4t:observe f due",
		"pure f\n//go4t:require f due", "interfere f timePasses\n//go4t:pure f",
		"observe f due Clock.Now\n//go4t:pure Clock.Now", "require f due\n//go4t:observe g due f",
	} {
		if _, err := Parse(clockPolicy + "//go4t:" + text); err == nil {
			t.Errorf("accepted //go4t:%s", text)
		}
	}
}

func TestFreshnessRejectsInvalidWorld(t *testing.T) {
	for _, decl := range []string{
		"", "type Data = Data{ok: Bool}\nalias World = Data", "type World = Empty | Full{ok: Bool}",
		"type World = World(Int)", "type World[A] = World{item: A}", "type World = World{n: Float}",
		"type World = World{_private: String}", "type World = World{xs: List[Int]}",
		"type World = World{s: Int, ſ: Int}",
	} {
		if _, err := Parse("package policy\n" + decl + "\n//go4t:pure logDecision"); err == nil {
			t.Errorf("accepted invalid record %q", decl)
		}
	}
}

func TestFreshnessChecksBindingsWithoutStable(t *testing.T) {
	for _, text := range []string{
		"func bad(w World) Int { w.now }\n//go4t:observe f bad",
		"func bad(w Int) Bool { true }\n//go4t:require f !bad",
		"func bad(w World, x Bool) Bool { x }\n//go4t:interfere f bad",
		"func bad[A](w World) Bool { true }\n//go4t:require f bad",
		"func _bad(w World) Bool { true }\n//go4t:observe f _bad",
		"extern func bad(w World) Bool = \"foreign\".Bad\n//go4t:observe f bad",
		"func bad(w World) IO[Bool] { ioPure(true) }\n//go4t:require f bad",
		"func broken(w World) Bool { w.now }\n//go4t:require f due",
		"law wrong(w World) { w.now < w.now }\n//go4t:require f due",
	} {
		if _, err := Parse(clockPolicy + text); err == nil {
			t.Errorf("accepted invalid binding policy: %s", text)
		}
	}
}
