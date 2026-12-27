package extract_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/reoring/go4t/extract"
	"github.com/reoring/go4t/internal/freshness"
)

func freshnessFixture(t *testing.T, source string) (string, freshness.Bindings) {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "go.mod", "module example.org/gate\n\ngo 1.22\n")
	write(t, dir, "calls.go", `package gate
type Clock interface { Now() int64 }
type Gate interface { Now() int64; ObserveWakeRequest() bool; Open(); Drain() }
type Controller struct{}
type Flag bool
func (f *Flag) Reset() { *f = false }
func (*Controller) Retire() {}
func drainDue(now, deadline int64) bool { return now >= deadline }
func observeWakeRequest() bool { return false }
func expired() bool { return true }
func openGate() {}
func refresh() int64 { return 0 }
func commit(int64) {}
func logDecision(bool) {}
func unknown() bool { return true }
`)
	path := write(t, dir, "decision.go", "package gate\n"+source)
	return path, freshness.Bindings{
		Observe: map[string]freshness.Observation{
			"drainDue": {Fact: "due", Clock: "Clock.Now"},
			"expired":  {Fact: "expired"},
		},
		Interfere: map[string]string{
			"observeWakeRequest": "timePasses", "Gate.ObserveWakeRequest": "timePasses",
			"refresh": "reschedule", "commit": "committed",
			"Flag.Reset": "cleared",
		},
		Require: map[string][]freshness.Fact{
			"openGate":          {{Name: "due", Negated: true}},
			"Gate.Open":         {{Name: "due", Negated: true}},
			"Gate.Drain":        {{Name: "due"}},
			"Controller.Retire": {{Name: "expired"}},
			"commit":            {{Name: "due", Negated: true}, {Name: "expired"}},
		},
		Pure: map[string]bool{"logDecision": true},
	}
}

func freshnessUses(t *testing.T, path, name string, b freshness.Bindings, count int) []freshness.Use {
	t.Helper()
	uses, err := extract.Freshness(path, name, b)
	if err != nil || len(uses) != count {
		t.Fatalf("%s: got %+v, %v; want %d uses", name, uses, err, count)
	}
	return uses
}

func checkFreshnessUse(t *testing.T, u freshness.Use, fact, from, sink string, changes ...string) {
	t.Helper()
	var source string
	if u.Established != nil {
		source = u.Established.Call
	}
	var got []string
	for _, change := range u.Changes {
		got = append(got, change.Call+":"+change.Under)
	}
	if u.Fact.String() != fact || source != from || u.Consumed.Call != sink || !reflect.DeepEqual(got, changes) {
		t.Fatalf("got %+v (source %q); want %s from %q at %s after %v", u, source, fact, from, sink, changes)
	}
}

func TestFreshnessObservationOrder(t *testing.T) {
	path, b := freshnessFixture(t, `func before(clock Clock, deadline int64) {
	due := drainDue(clock.Now(), deadline)
	wake := observeWakeRequest()
	if !wake && !due {
		openGate()
	}
}
func after(clock Clock, deadline int64) {
	wake := observeWakeRequest()
	due := drainDue(clock.Now(), deadline)
	if !wake && !due { openGate() }
}`)
	u := freshnessUses(t, path, "before", b, 1)[0]
	checkFreshnessUse(t, u, "!due", "Clock.Now", "openGate", "observeWakeRequest:timePasses")
	if u.Established.At != path+":3:18" || u.Changes[0].At != path+":4:10" || u.Consumed.At != path+":6:3" {
		t.Fatalf("wrong source positions: %v, %v, %v", u.Established, u.Changes, u.Consumed)
	}
	checkFreshnessUse(t, freshnessUses(t, path, "after", b, 1)[0], "!due", "Clock.Now", "openGate")
}

func TestFreshnessInterfaceGuards(t *testing.T) {
	path, b := freshnessFixture(t, `func Reconcile(g Gate, deadline int64) {
	due := drainDue(g.Now(), deadline)
	if g.ObserveWakeRequest() { return }
	if due { g.Drain() } else { g.Open() }
}`)
	b.Observe["drainDue"] = freshness.Observation{Fact: "due", Clock: "Gate.Now"}
	uses := freshnessUses(t, path, "Reconcile", b, 2)
	checkFreshnessUse(t, uses[0], "due", "Gate.Now", "Gate.Drain", "Gate.ObserveWakeRequest:timePasses")
	checkFreshnessUse(t, uses[1], "!due", "Gate.Now", "Gate.Open", "Gate.ObserveWakeRequest:timePasses")
}

func TestFreshnessRecheckAndCachedClock(t *testing.T) {
	path, b := freshnessFixture(t, `func decide(clock Clock, deadline int64) {
	now := clock.Now()
	cached := now
	due := drainDue(now, deadline)
	if due { return }
	observeWakeRequest()
	now = clock.Now()
	logDecision(drainDue(now, deadline))
	openGate()
	if drainDue(cached, deadline) { return }
	openGate()
	if due = drainDue(now, deadline); due { return }
	openGate()
}`)
	uses := freshnessUses(t, path, "decide", b, 3)
	for _, u := range uses[:2] {
		checkFreshnessUse(t, u, "!due", "Clock.Now", "openGate", "observeWakeRequest:timePasses")
		if u.Established.At != path+":3:9" {
			t.Fatalf("unguarded or cached recheck changed the read: %v", u.Established)
		}
	}
	checkFreshnessUse(t, uses[2], "!due", "Clock.Now", "openGate")
	if uses[2].Established.At != path+":8:8" {
		t.Fatalf("revalidation did not use the new read: %v", uses[2].Established)
	}
}

func TestFreshnessCachedArgumentWithoutPriorGuard(t *testing.T) {
	path, b := freshnessFixture(t, `func decide(clock Clock) {
	now := clock.Now()
	cached := now
	now = refresh()
	if !drainDue(cached, now) { openGate() }
}`)
	u := freshnessUses(t, path, "decide", b, 1)[0]
	checkFreshnessUse(t, u, "!due", "Clock.Now", "openGate", "refresh:reschedule")
}

func TestFreshnessShortCircuitAndAliases(t *testing.T) {
	path, b := freshnessFixture(t, `func decide(clock Clock, deadline int64) {
	var skipped bool
	if skipped && unknown() { go unknown() }
	if true || unknown() { logDecision(skipped) }
	due := drainDue(Clock.Now(clock), deadline)
	var ready = !due
	ready, due = due, ready
	if ready || observeWakeRequest() { return }
	if !due { unknown() }
	if yes := due != false; yes { openGate() } else { unknown() }
	return
	defer unknown()
}`)
	u := freshnessUses(t, path, "decide", b, 1)[0]
	checkFreshnessUse(t, u, "!due", "Clock.Now", "openGate", "observeWakeRequest:timePasses")
}

func TestFreshnessMissingGuards(t *testing.T) {
	path, b := freshnessFixture(t, `func decide(clock Clock, deadline int64, bypass bool) {
	due := drainDue(clock.Now(), deadline)
	if due := false; !due { openGate() }
	alias := due
	due = false
	if !due { openGate() }
	if bypass || !alias { openGate() }
}`)
	uses := freshnessUses(t, path, "decide", b, 4)
	for _, u := range uses[:3] {
		checkFreshnessUse(t, u, "!due", "", "openGate")
	}
	checkFreshnessUse(t, uses[3], "!due", "Clock.Now", "openGate")
}

func TestFreshnessSignedFactsAndCallEntry(t *testing.T) {
	path, b := freshnessFixture(t, `func decide(clock Clock) {
	if !expired() { return }
	if drainDue(clock.Now(), refresh()) { return }
	commit(refresh())
	openGate()
}`)
	uses := freshnessUses(t, path, "decide", b, 3)
	checkFreshnessUse(t, uses[0], "!due", "Clock.Now", "commit", "refresh:reschedule", "refresh:reschedule")
	checkFreshnessUse(t, uses[1], "expired", "expired", "commit", "refresh:reschedule", "refresh:reschedule")
	checkFreshnessUse(t, uses[2], "!due", "Clock.Now", "openGate", "refresh:reschedule", "refresh:reschedule", "commit:committed")
	if uses[0].Changes[0].At == uses[0].Changes[1].At {
		t.Fatalf("lost distinct calls to refresh: %+v", uses[0].Changes)
	}
}

func TestFreshnessBranchHistories(t *testing.T) {
	path, b := freshnessFixture(t, `func (c *Controller) decide(route bool) {
	if !expired() { c.Retire(); return }
	if route { observeWakeRequest() } else { refresh() }
	(*Controller).Retire(c)
}`)
	uses := freshnessUses(t, path, "Controller.decide", b, 3)
	checkFreshnessUse(t, uses[0], "expired", "", "Controller.Retire")
	checkFreshnessUse(t, uses[1], "expired", "expired", "Controller.Retire", "observeWakeRequest:timePasses")
	checkFreshnessUse(t, uses[2], "expired", "expired", "Controller.Retire", "refresh:reschedule")
}

func TestFreshnessUnsupported(t *testing.T) {
	for _, tc := range []struct{ name, body, reason string }{
		{"unclassified", "unknown()", "unclassified call to unknown"},
		{"shadowedCallee", "openGate := callback; openGate()", "indirect call to openGate"},
		{"implicitAddress", "flag := Flag(expired()); flag.Reset()", "mutable receiver flag"},
		{"missingClock", "drainDue(deadline, deadline)", "missing clock argument Clock.Now"},
		{"ambiguousClock", "drainDue(clock.Now(), clock.Now())", "ambiguous clock argument Clock.Now"},
		{"async", "go openGate()", "GoStmt"},
		{"defer", "defer openGate()", "DeferStmt"},
		{"loop", "for { openGate() }", "ForStmt"},
		{"budget", strings.Repeat("if observeWakeRequest() {}\n", 11), "path budget"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, b := freshnessFixture(t, "func decide(clock Clock, deadline int64, callback func()) {\nopenGate()\n"+tc.body+"\n}")
			uses, err := extract.Freshness(path, "decide", b)
			if uses != nil || err == nil || !strings.Contains(err.Error(), "decision.go:") || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("got %+v, %v; want no partial results and %q with site", uses, err, tc.reason)
			}
		})
	}
}
