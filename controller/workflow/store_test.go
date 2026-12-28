package workflow

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fixture struct {
	dir string
	now time.Time
	g   Grant
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	now := time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	return &fixture{
		dir: filepath.Join(t.TempDir(), "registry"), now: now,
		g: Grant{Key: Key{Owner: "uid-a", Target: "objects/a"}, Epoch: 1, Deadline: now.Add(time.Hour)},
	}
}

func (f *fixture) open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(f.dir, func() time.Time { return f.now })
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func wantError(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func wantState(t *testing.T, s *Store, k Key, want State) {
	t.Helper()
	got, err := s.Observe(t.Context(), k)
	if err != nil || got != want {
		t.Fatalf("Observe(%+v) = %v, %v; want %v", k, got, err, want)
	}
}

func wantBinding(t *testing.T, s *Store, k Key, want *Registration) {
	t.Helper()
	got, found, err := s.Lookup(t.Context(), k)
	if err != nil || found != (want != nil) || found && got != *want {
		t.Fatalf("Lookup(%+v) = %+v, %v, %v; want %+v", k, got, found, err, want)
	}
}

// Replay the model's ReadGrant, Submit, <interference>, Accept with two
// handles. In the unfenced control the pre-interference grant still suffices.
func TestDelayedRequest(t *testing.T) {
	for _, tc := range []struct {
		event string
		want  error
		state State
	}{
		{"Replace", ErrStaleGrant, Granted},
		{"Withdraw", ErrRevoked, Revoked},
		{"Tick", ErrExpired, Granted},
		{"PastDeadline", ErrExpired, Granted},
		{"Close", ErrClosed, Closed},
	} {
		t.Run(tc.event, func(t *testing.T) {
			ctx := t.Context()
			f := newFixture(t)
			receiver, authority := f.open(t), f.open(t)
			wantError(t, authority.Authorize(ctx, f.g), nil)
			request, err := receiver.Current(ctx, f.g.Key)
			wantError(t, err, nil)
			switch tc.event {
			case "Replace":
				f.g.Epoch++ // same deadline, only the fencing token changed
				wantError(t, authority.Authorize(ctx, f.g), nil)
			case "Withdraw":
				wantError(t, authority.Revoke(ctx, f.g.Key), nil)
			case "Tick":
				f.now = request.Deadline
			case "PastDeadline":
				f.now = request.Deadline.Add(time.Nanosecond)
			case "Close":
				wantError(t, authority.Close(ctx, f.g.Key), nil)
			}
			wantError(t, receiver.Apply(ctx, request), tc.want)
			restarted := f.open(t)
			wantError(t, restarted.Apply(ctx, request), tc.want)
			wantBinding(t, restarted, f.g.Key, nil)
			wantState(t, restarted, f.g.Key, tc.state)
			got, err := restarted.Current(ctx, f.g.Key)
			if tc.event == "Replace" {
				if err != nil || got != f.g {
					t.Fatalf("Current = %+v, %v; want %+v", got, err, f.g)
				}
			} else {
				wantError(t, err, tc.want)
				if got != (Grant{}) {
					t.Fatalf("denial leaked grant: %+v", got)
				}
			}
		})
	}
}

// The shortest unfenced witness: ReadGrant, Submit, Replace, Accept.
// Keeping the same serialized storage but moving the permission check to
// submission allows a stale binding to become visible under the new grant.
func TestUnfencedCounterexample(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	s := f.open(t)
	wantError(t, s.Authorize(ctx, f.g), nil)
	request, err := s.Current(ctx, f.g.Key)
	wantError(t, err, nil)
	f.g.Epoch++
	wantError(t, s.Authorize(ctx, f.g), nil)
	wantError(t, s.Apply(ctx, request), ErrStaleGrant)
	wantBinding(t, s, f.g.Key, nil)

	// Test-only receiver: enforce closure, but trust the submitted lease.
	wantError(t, s.transaction(ctx, request.Key, func(r *record) error {
		if r.State == Closed {
			return ErrClosed
		}
		r.Registration = &Registration{Grant: request, AcceptedAt: s.now()}
		return nil
	}), nil)
	reopened := f.open(t)
	current, err := reopened.Current(ctx, f.g.Key)
	wantError(t, err, nil)
	binding, found, err := reopened.Lookup(ctx, f.g.Key)
	if err != nil || !found || binding.Grant.Epoch >= current.Epoch {
		t.Fatalf("no stale registration: %+v, %v, %v; current %+v", binding, found, err, current)
	}
}

// Drop only successful replies, after the receiver has committed.
func loseReply(err error) error {
	if err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}

func TestLostRepliesAndRenewal(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	k := f.g.Key
	s := f.open(t)
	wantState(t, s, k, Absent)
	_, err := s.Current(ctx, k)
	wantError(t, err, ErrNoGrant)
	wantError(t, s.Apply(ctx, f.g), ErrNoGrant)
	wantError(t, s.Authorize(ctx, f.g), nil)
	request, err := s.Current(ctx, k)
	wantError(t, err, nil)
	f.now = request.Deadline.Add(-time.Nanosecond)
	wantError(t, loseReply(s.Apply(ctx, request)), io.ErrUnexpectedEOF)
	first := &Registration{Grant: f.g, AcceptedAt: f.now}
	s = f.open(t)
	wantState(t, s, k, Applied)
	wantBinding(t, s, k, first)
	f.now = request.Deadline
	wantError(t, s.Apply(ctx, request), ErrExpired)
	wantBinding(t, s, k, first)
	wantError(t, s.Revoke(ctx, k), nil)
	wantState(t, s, k, Revoked)
	wantBinding(t, s, k, first)
	wantError(t, s.Authorize(ctx, request), ErrRevoked)
	next := Grant{Key: k, Epoch: 2, Deadline: f.now.Add(time.Hour)}
	wantError(t, s.Authorize(ctx, next), nil)
	wantState(t, s, k, Granted)
	wantBinding(t, s, k, first) // issuing a lease does not refresh a projection
	wantError(t, s.Authorize(ctx, request), ErrStaleGrant)
	wantError(t, s.Apply(ctx, request), ErrStaleGrant)
	wantError(t, loseReply(s.Apply(ctx, next)), io.ErrUnexpectedEOF)
	second := &Registration{Grant: next, AcceptedAt: f.now}
	f.now = f.now.Add(time.Minute)
	s = f.open(t)
	wantError(t, s.Authorize(ctx, next), nil)
	wantError(t, s.Apply(ctx, next), nil)
	wantState(t, s, k, Applied)
	wantBinding(t, s, k, second) // idempotency includes the original acceptance time
	wantError(t, loseReply(s.Close(ctx, k)), io.ErrUnexpectedEOF)
	s = f.open(t)
	wantState(t, s, k, Closed)
	wantBinding(t, s, k, nil)
	wantError(t, s.Close(ctx, k), nil)
	wantError(t, s.Apply(ctx, next), ErrClosed)
}

func TestCloseFirstIsTerminalOnlyForExactKey(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	s := f.open(t)
	wantError(t, s.Close(ctx, f.g.Key), nil)
	s = f.open(t)
	wantError(t, s.Revoke(ctx, f.g.Key), nil)
	wantError(t, s.Authorize(ctx, f.g), ErrClosed)
	wantError(t, s.Apply(ctx, f.g), ErrClosed)
	for _, k := range []Key{{Owner: "uid-b", Target: f.g.Key.Target}, {Owner: f.g.Key.Owner, Target: "../other"}} {
		other := f.g
		other.Key = k
		wantState(t, s, k, Absent)
		wantError(t, s.Authorize(ctx, other), nil)
		wantError(t, s.Apply(ctx, other), nil)
		wantBinding(t, s, k, &Registration{Grant: other, AcceptedAt: f.now})
	}
	wantState(t, s, f.g.Key, Closed)
	wantBinding(t, s, f.g.Key, nil)
}

func TestExactGrantBinding(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	s := f.open(t)
	wantError(t, s.Close(ctx, Key{Target: "only"}), ErrInvalidKey)
	wantError(t, s.Authorize(ctx, Grant{Key: f.g.Key, Deadline: f.g.Deadline}), ErrInvalidGrant)
	wantError(t, s.Authorize(ctx, Grant{Key: f.g.Key, Epoch: 1, Deadline: f.now}), ErrExpired)
	wantError(t, s.Authorize(ctx, f.g), nil)
	forged := f.g
	forged.Deadline = forged.Deadline.Add(time.Nanosecond)
	wantError(t, s.Authorize(ctx, forged), ErrStaleGrant)
	wantError(t, s.Apply(ctx, forged), ErrStaleGrant)
	forged = f.g
	forged.Key.Owner = "uid-b"
	wantError(t, s.Apply(ctx, forged), ErrNoGrant)
	wantBinding(t, s, f.g.Key, nil)
	wantError(t, s.Revoke(ctx, f.g.Key), nil)
	wantError(t, f.open(t).Authorize(ctx, f.g), ErrRevoked)
	wantError(t, s.Apply(ctx, f.g), ErrRevoked)
}

func TestConcurrentCloseWins(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	a, b := f.open(t), f.open(t)
	wantError(t, a.Authorize(ctx, f.g), nil)
	applied := make(chan error, 1)
	go func() { applied <- a.Apply(ctx, f.g) }()
	closeErr := b.Close(ctx, f.g.Key)
	if err := <-applied; err != nil && !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	wantError(t, closeErr, nil)
	wantState(t, a, f.g.Key, Closed)
	wantBinding(t, b, f.g.Key, nil)
}

func TestUnreadableRecordCannotBecomeAbsenceOrAuthority(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	s := f.open(t)
	wantError(t, s.Close(ctx, f.g.Key), nil)
	entries, err := os.ReadDir(f.dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected one receipt: %v, %v", entries, err)
	}
	path := filepath.Join(f.dir, entries[0].Name())
	wantError(t, os.WriteFile(path, []byte("{}"), 0600), nil)
	if _, err := s.Observe(ctx, f.g.Key); err == nil {
		t.Fatal("bad record treated as an observation")
	}
	if err := s.Authorize(ctx, f.g); err == nil {
		t.Fatal("bad record overwritten by a grant")
	}
}

func TestPendingRetry(t *testing.T) {
	for _, err := range []error{nil, ErrNoGrant, ErrRevoked, ErrExpired} {
		if got := RetryFor(err, 0); got != (Retry{Wake: Watch}) {
			t.Fatalf("watch wait for %v: %+v", err, got)
		}
		if got := RetryFor(err, time.Second); got != (Retry{Wake: Timer, After: time.Second}) {
			t.Fatalf("bounded wait for %v: %+v", err, got)
		}
	}
	for _, err := range []error{io.ErrUnexpectedEOF, ErrStaleGrant} {
		if got := RetryFor(err, time.Second); got != (Retry{Wake: Backoff, Err: err}) {
			t.Fatalf("queue retry for %v: %+v", err, got)
		}
	}
	if got := RetryFor(fmt.Errorf("submission: %w", ErrClosed), time.Second); got != (Retry{Wake: Terminal, Reason: ErrClosed, RecoverOn: NewOwner}) {
		t.Fatalf("closed key: %+v", got)
	}
	if got := RetryFor(nil, -1); got.Wake != Terminal || got.Reason == nil || got.RecoverOn != CorrectInput {
		t.Fatalf("unbounded wait: %+v", got)
	}
}
