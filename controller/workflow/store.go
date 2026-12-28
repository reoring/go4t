package workflow

import (
	"context"
	"errors"
	"time"
)

var (
	ErrInvalidKey   = errors.New("workflow: invalid operation key")
	ErrInvalidGrant = errors.New("workflow: invalid grant")
	ErrNoGrant      = errors.New("workflow: no grant")
	ErrStaleGrant   = errors.New("workflow: grant does not match current epoch and deadline")
	ErrRevoked      = errors.New("workflow: grant revoked")
	ErrExpired      = errors.New("workflow: deadline reached")
	ErrClosed       = errors.New("workflow: operation closed")
)

// Store is a local registry of target bindings, not a journal for writes to
// another system. Authority, the actual binding and the terminal receipt are
// in one transaction. Only the authority should have access to Authorize and
// Revoke; pass Provider to the reconciler.
type Store struct {
	dir string
	now func() time.Time
}

var _ Provider = (*Store)(nil)

// Registration is a materialized owner-to-target binding. Its deadline bounds
// acceptance, not its lifetime. Only Close removes a registration.
type Registration struct {
	Grant      Grant
	AcceptedAt time.Time
}

type record struct {
	State        State
	Grant        Grant
	Registration *Registration
}

// Authorize issues a positive, strictly increasing epoch. An identical retry
// of a live grant does not extend it or disturb a completed application.
func (s *Store) Authorize(ctx context.Context, g Grant) error {
	g.Deadline = g.Deadline.UTC()
	return s.transaction(ctx, g.Key, func(r *record) error {
		switch {
		case r.State == Closed:
			return ErrClosed
		case g.Epoch == 0 || g.Deadline.IsZero():
			return ErrInvalidGrant
		case g.Epoch < r.Grant.Epoch || g.Epoch == r.Grant.Epoch && g != r.Grant:
			return ErrStaleGrant
		case g == r.Grant && r.State == Revoked:
			return ErrRevoked
		case !s.now().Before(g.Deadline):
			return ErrExpired
		}
		if g != r.Grant {
			r.State, r.Grant = Granted, g
		}
		return nil
	})
}

// Revoke withdraws the current permission, retaining its epoch high-water
// mark. It neither undoes a previously accepted effect nor reopens a key.
func (s *Store) Revoke(ctx context.Context, k Key) error {
	return s.transaction(ctx, k, func(r *record) error {
		if r.State == Granted || r.State == Applied {
			r.State = Revoked
		}
		return nil
	})
}

func (r *record) permission(now time.Time) error {
	switch r.State {
	case Absent:
		return ErrNoGrant
	case Revoked:
		return ErrRevoked
	case Closed:
		return ErrClosed
	}
	if !now.Before(r.Grant.Deadline) {
		return ErrExpired
	}
	return nil
}

// Current reads a live grant without issuing or renewing one. It is not a
// reservation: permission can change before the request reaches Apply.
func (s *Store) Current(ctx context.Context, k Key) (Grant, error) {
	var g Grant
	err := s.transaction(ctx, k, func(r *record) error {
		if err := r.permission(s.now()); err != nil {
			return err
		}
		g = r.Grant
		return nil
	})
	return g, err
}

// Apply samples the receiver clock under the lock, after reloading authority.
// This is the acceptance point for a committed registration. Even a duplicate
// must still be authorized; observe the durable outcome after a lost reply.
func (s *Store) Apply(ctx context.Context, g Grant) error {
	g.Deadline = g.Deadline.UTC()
	return s.transaction(ctx, g.Key, func(r *record) error {
		now := s.now().UTC()
		if err := r.permission(now); err != nil {
			return err
		}
		if g != r.Grant {
			return ErrStaleGrant
		}
		if r.State != Applied {
			r.Registration = &Registration{Grant: g, AcceptedAt: now}
			r.State = Applied
		}
		return nil
	})
}

// Close removes the binding and installs a permanent receipt in the same
// commit, including when no grant has ever existed. No live lease is needed.
func (s *Store) Close(ctx context.Context, k Key) error {
	return s.transaction(ctx, k, func(r *record) error {
		*r = record{State: Closed, Grant: Grant{Key: k}}
		return nil
	})
}

// Observe reports durable progress, not current permission. Applied refers
// to the latest grant. Granted or Revoked can coexist with an older binding.
func (s *Store) Observe(ctx context.Context, k Key) (State, error) {
	var state State
	err := s.transaction(ctx, k, func(r *record) error {
		state = r.State
		return nil
	})
	return state, err
}

// Lookup resolves the actual binding independently of grant status. A false
// result without error means no registration, not a terminal receipt.
func (s *Store) Lookup(ctx context.Context, k Key) (Registration, bool, error) {
	var binding Registration
	var found bool
	err := s.transaction(ctx, k, func(r *record) error {
		if r.Registration != nil {
			binding, found = *r.Registration, true
		}
		return nil
	})
	return binding, found, err
}
