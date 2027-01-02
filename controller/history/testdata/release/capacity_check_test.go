package release_test

import (
	"strings"
	"testing"

	v5 "example.org/consumer/v5/operator"
)

var wire = map[byte]v5.Event{'A': v5.EventApprove, 'P': v5.EventPublish, 'R': v5.EventRevoke, 'W': v5.EventWithdraw}

// The reference uses the generated wire reader and concrete completion
// sequences instead of recurrence or thresholds. Use a representative
// prefix for the phase and account for the independent slot budget here.
func checkSchedule(t *testing.T, p *schedule, publish bool) {
	t.Helper()
	project := func(h string) v5.State { s, err := v5.Project(h); must(t, err); return s }
	finish := func(h string, left int) bool {
		wait := func(suffix string) bool { return len(suffix) <= left && project(h+suffix) == v5.StateWaiting }
		switch project(h) {
		case v5.StateWaiting:
			return true
		case v5.StateLive:
			return wait("W")
		case v5.StateApproved:
			return (wait("R") || wait("W")) && (!publish || project(h+"P") == v5.StateLive && wait("PW"))
		}
		t.Fatalf("unknown phase after %s", h)
		return false
	}
	checked, allowed, viable := 0, 0, 0
	for left, layer := range p {
		for _, h := range []string{"", "A", "AP"} {
			s := project(h)
			if layer.Viable[s] != finish(h, left) {
				t.Fatalf("wrong viability at %s/%d", s, left)
			}
			if layer.Viable[s] {
				viable++
			}
			for code, e := range wire {
				next := h + string(code)
				want := left > 0 && project(next) != s && finish(next, left-1)
				if got := layer.Allow[s][e]; got != want {
					t.Fatalf("%s %s left %d: got %t want %t", s, e, left, got, want)
				}
				checked++
				if want {
					allowed++
				}
			}
		}
	}
	if checked != 780 {
		t.Fatal(checked)
	}
	t.Logf("publish=%t: %d viable phase/budget pairs, %d allowed of %d", publish, viable, allowed, checked)
	// Actual-length, accepted prefixes: exactly two or three positions free.
	prefix := strings.Repeat("AR", 31)
	if publish {
		if replaySchedule(t, p, prefix) != v5.StateWaiting || p[2].Allow[v5.StateWaiting][v5.EventApprove] {
			t.Fatal("cannot finish a new approval at two slots")
		}
	} else if replaySchedule(t, p, prefix+"AR") != v5.StateWaiting || p[1].Allow[v5.StateApproved][v5.EventPublish] {
		t.Fatal("cancellation must remain possible without publication")
	}
	prefix = strings.Repeat("AR", 29) + "APW"
	if replaySchedule(t, p, prefix+"APW") != v5.StateWaiting {
		t.Fatal("three slots must permit a complete release")
	}
	if replaySchedule(t, p, "APWAPW") != v5.StateWaiting {
		t.Fatal("second release blocked")
	}
}

func replaySchedule(t *testing.T, p *schedule, history string) v5.State {
	t.Helper()
	s := v5.Initial()
	for i := range len(history) {
		e := wire[history[i]]
		if !p[historyLimit-i].Allow[s][e] {
			t.Fatalf("rejected %s after %s", e, history[:i])
		}
		next, err := v5.Project(history[:i+1])
		must(t, err)
		if next == s {
			t.Fatalf("wasted a slot on %s", history[:i+1])
		}
		s = next
	}
	return s
}
