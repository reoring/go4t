package workflow

import (
	"errors"
	"time"
)

type Wake uint8

const (
	Watch    Wake = iota + 1 // wait for a registered change notification
	Timer                    // observe again after After
	Backoff                  // return Err to the queue
	Terminal                 // report Reason; only RecoverOn permits another attempt
)

type Recovery uint8

const (
	CorrectInput Recovery = iota + 1
	NewOwner              // never reopen the original operation
)

type Retry struct {
	Wake      Wake
	After     time.Duration
	Err       error
	Reason    error
	RecoverOn Recovery
}

// RetryFor schedules a pending live operation, not a completed pass or cleanup.
// A zero poll asserts a reliable watch on the awaited change (including grant
// renewal). Without one, supply a positive maximum wait. A stale submission or
// unknown outcome goes through queue backoff: always observe again, never
// resubmit the old request. No retry grants permission or replaces a receipt.
func RetryFor(err error, poll time.Duration) Retry {
	switch {
	case errors.Is(err, ErrClosed):
		return Retry{Wake: Terminal, Reason: ErrClosed, RecoverOn: NewOwner}
	case errors.Is(err, ErrInvalidKey), errors.Is(err, ErrInvalidGrant):
		return Retry{Wake: Terminal, Reason: err, RecoverOn: CorrectInput}
	case err == nil, errors.Is(err, ErrNoGrant), errors.Is(err, ErrRevoked), errors.Is(err, ErrExpired):
		if poll < 0 {
			return Retry{Wake: Terminal, Reason: errors.New("workflow: negative poll interval"), RecoverOn: CorrectInput}
		}
		if poll == 0 {
			return Retry{Wake: Watch}
		}
		return Retry{Wake: Timer, After: poll}
	default:
		return Retry{Wake: Backoff, Err: err}
	}
}
