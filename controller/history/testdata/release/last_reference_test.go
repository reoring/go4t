package release_test

import (
	"testing"

	"example.org/consumer/model"
)

// Independent of the refinement loop: use ordinary unrestricted v5 appends
// and a numeric history length. A path takes at most one 63 -> 64 edge.
// Prefix violations and both positive witnesses are checked before that edge;
// suffixes are closed under all remaining external operations, including an
// outstanding send. A rejected append at 63 leaves that same prefix intact.
type lastChecks struct {
	live, approved   permissions // rows with a bad full suffix
	withdraw, cancel permissions // admissible exits required at length 63
}

func (r lastChecks) accepts(p permissions, strict bool) bool {
	if p&r.live != 0 || p&r.withdraw == 0 {
		return false
	}
	return !strict || p&r.approved == 0 && p&r.cancel != 0
}

func lastReference(t *testing.T, replace permissions) lastChecks {
	t.Helper()
	events, _, _, _, err := releasePlan()
	must(t, err)
	appending := map[model.Event]int{model.EventApprove: 0, model.EventPublish: 1, model.EventRevoke: 2, model.EventWithdraw: 3}
	phaseIndex := map[model.CoreState]int{model.CoreStateWaiting: 0, model.CoreStateApproved: 1, model.CoreStateLive: 2}
	length := func(s model.State) int {
		if s.Used.Full {
			return 64
		}
		return 8*int(s.Used.High) + int(s.Used.Low)
	}
	step := func(s model.State, e model.Event) model.State {
		return model.ApplyEvent(s, e, model.Contract{Guard: model.GuardSameGrant}, replace.allows(s.Phase))
	}
	type node struct {
		s   model.State
		bit permissions
	}
	initial := node{s: model.Initial()}
	queue := []node{initial}
	seen := map[node]bool{initial: true}
	var r lastChecks
	var covered permissions
	var published, republished bool
	for i := 0; i < len(queue); i++ {
		n := queue[i]
		s := n.s
		used := length(s)
		if s.Wrong || s.Stale {
			t.Fatalf("unexpected non-capacity breach at %d: %+v", used, s)
		}
		if used == 64 {
			if n.bit == 0 {
				t.Fatal("missing terminal row")
			}
			if s.Phase == model.CoreStateLive {
				r.live |= n.bit
			}
			if s.Phase == model.CoreStateApproved {
				r.approved |= n.bit
			}
		} else {
			published = published || model.Published(s)
			republished = republished || model.Republished(s)
		}
		for _, e := range events {
			next := node{s: step(s, e), bit: n.bit}
			j, appendEvent := appending[e]
			want := used
			if appendEvent && used < 64 {
				want++
			}
			if length(next.s) != want {
				t.Fatalf("%s at %d: counter %d, want %d", e, used, length(next.s), want)
			}
			if used < 63 && (s.Phase == model.CoreStateLive || s.Phase == model.CoreStateApproved) && e == model.EventWithdraw && next.s.Phase != model.CoreStateWaiting {
				t.Fatal("prefix cannot withdraw")
			}
			if used == 63 && appendEvent {
				next.bit = 1 << (4*phaseIndex[s.Phase] + j)
				covered |= next.bit
				if next.s.Phase == model.CoreStateWaiting {
					if s.Phase == model.CoreStateLive && e == model.EventWithdraw {
						r.withdraw |= next.bit
					}
					if s.Phase == model.CoreStateApproved && (e == model.EventRevoke || e == model.EventWithdraw) {
						r.cancel |= next.bit
					}
				}
			}
			if !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	if !published || !republished || covered != lastPermissions {
		t.Fatalf("incomplete reference: published=%t republished=%t rows=%012b", published, republished, covered)
	}
	t.Logf("reference: %d tagged states, all 12 boundary inputs reached, full Live=%012b Approved=%012b W exits=%012b cancellation exits=%012b", len(seen), r.live, r.approved, r.withdraw, r.cancel)
	return r
}
