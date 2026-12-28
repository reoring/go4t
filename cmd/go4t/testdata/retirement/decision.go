// Package retirement manages the lifetime of a revision-bound scratch branch.
package retirement

type snapshot struct {
	enabled, deleting, branch, preview, finalizer bool
	receipt, receiptKnown                         bool
	previous, revision                            string
}

type operation uint8

// Deliberately not in go4t constructor order.
const (
	idle operation = iota + 10
	retired
	record
	rearm
	remove
	release
	ensure
	clearStatus
)

type plan struct{ action operation }

func decide(s snapshot) plan {
	if s.deleting || !s.enabled {
		switch {
		case s.branch:
			return plan{remove}
		case s.preview:
			return plan{clearStatus}
		case s.finalizer || s.previous != "":
			return plan{release}
		}
		return plan{idle}
	}
	switch {
	case s.branch:
		return plan{ensure}
	case s.previous != "":
		if s.revision != "" && s.revision != s.previous {
			return plan{rearm}
		}
		return plan{retired}
	case !s.receipt:
		return plan{ensure}
	case s.receiptKnown:
		return plan{record}
	default:
		return plan{retired}
	}
}
