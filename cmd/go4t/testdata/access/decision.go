package access

type seen struct {
	ready, connected, revoked, fault, replaced, retry, logged bool
}

type action uint8

const (
	wait action = iota + 1
	publish
	preserve
	withdraw
)

func decide(s seen) action {
	if s.revoked || s.fault || s.replaced {
		return withdraw
	}
	if s.ready {
		return publish
	}
	if s.connected {
		return preserve
	}
	return wait
}
