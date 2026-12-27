// Package before uses an observation made before the wake request lookup.
package before

type Gate interface {
	Now() int64
	ObserveWakeRequest() bool
	Open()
	Drain()
}

func drainDue(now, deadline int64) bool { return now >= deadline }

func Reconcile(g Gate, deadline int64) {
	due := drainDue(g.Now(), deadline)
	if g.ObserveWakeRequest() {
		return
	}
	if due {
		g.Drain()
	} else {
		g.Open()
	}
}
