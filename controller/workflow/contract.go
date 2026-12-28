// Package workflow models an externally enforced, UID-bound operation.
package workflow

import (
	"context"
	"time"

	"k8s.io/apimachinery/pkg/types"
)

// Key is stable across retries and restarts. Target must not change while a
// cleanup obligation exists. An unrelated UID never reuses this operation.
type Key struct {
	Owner  types.UID
	Target string
}

// Grant belongs to one operation. Epochs never repeat for the same key.
type Grant struct {
	Key      Key
	Epoch    uint64
	Deadline time.Time
}

type State uint8

const (
	Absent State = iota
	Granted
	Applied
	Revoked
	Closing
	Closed
)

// Receiver maintains durable operation state across client restarts. Only
// Closed is a terminal receipt: every later Apply for that key must fail,
// including requests already in flight when Close committed.
type Receiver interface {
	Observe(context.Context, Key) (State, error)
	Apply(context.Context, Grant) error
	Close(context.Context, Key) error
}

// Provider supplies the current grant without ever creating or renewing one.
// Provision, renewal and withdrawal are separate authority from reconciliation.
type Provider interface {
	Receiver
	Current(context.Context, Key) (Grant, error)
}
