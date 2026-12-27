// Package after checks the clock after the wake request lookup.
package after

type Gate interface {
	Now() int64
	ObserveWakeRequest() bool
	Open()
	Drain()
}

func drainDue(now, deadline int64) bool { return now >= deadline }

func Reconcile(g Gate, deadline int64) {
	if g.ObserveWakeRequest() {
		return
	}
	due := drainDue(g.Now(), deadline)
	if due {
		g.Drain()
	} else {
		g.Open()
	}
}
