package workflow

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unicode/utf8"
)

// Open uses a private, stable directory on a local filesystem supporting
// directory flock, atomic rename and fsync. Its parent must exist. Every
// handle must use the same authoritative nondecreasing clock. The directory
// must not be replaced, rolled back or modified outside this protocol.
func Open(dir string, now func() time.Time) (*Store, error) {
	if dir == "" || now == nil {
		return nil, errors.New("workflow: directory and receiver clock required")
	}
	path, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("workflow: store path is not a directory")
	}
	// Also cover an overlapping Open that just created the directory.
	parent, err := os.Open(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	if err := parent.Sync(); err != nil {
		return nil, err
	}
	return &Store{dir: path, now: now}, nil
}

// Each transaction opens its own file description. Locking the directory,
// not a replaceable record inode, also serializes other handles and processes.
// A key's filename is bounded; the full identity is checked on read.
func (s *Store) transaction(ctx context.Context, k Key, change func(*record) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if k.Owner == "" || k.Target == "" || !utf8.ValidString(string(k.Owner)) || !utf8.ValidString(k.Target) {
		return ErrInvalidKey
	}
	name := fmt.Sprintf("%x-%x.json", sha256.Sum256([]byte(k.Owner)), sha256.Sum256([]byte(k.Target)))
	path := filepath.Join(s.dir, name)
	dir, err := os.Open(s.dir)
	if err != nil {
		return err
	}
	defer dir.Close() // releases the lock on every return, including failed commits
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	var before record
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &before); err != nil {
			return fmt.Errorf("workflow: reading record: %w", err)
		}
		if !before.valid(k) {
			return errors.New("workflow: inconsistent operation record")
		}
		// A previous process may have stopped between rename and directory
		// sync. Never acknowledge such a receipt until it is durable.
		if err := dir.Sync(); err != nil {
			return err
		}
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	next := before // registrations are immutable; replace, never edit in place
	if err := change(&next); err != nil {
		return err
	}
	if next == before {
		return nil
	}
	return commit(dir, path, next)
}

// Never interpret a malformed record as absence, authority or completion.
func (r record) valid(k Key) bool {
	if r.Grant.Key != k {
		return false
	}
	if r.State == Closed {
		return r.Grant == (Grant{Key: k}) && r.Registration == nil
	}
	if r.Grant.Epoch == 0 || r.Grant.Deadline.IsZero() {
		return false
	}
	current := false
	if p := r.Registration; p != nil {
		if p.Grant.Key != k || p.Grant.Epoch == 0 || p.Grant.Epoch > r.Grant.Epoch || !p.AcceptedAt.Before(p.Grant.Deadline) {
			return false
		}
		current = p.Grant.Epoch == r.Grant.Epoch
		if current && p.Grant != r.Grant {
			return false
		}
	}
	return r.State == Revoked || r.State == Granted && !current || r.State == Applied && current
}

func commit(dir *os.File, path string, next record) error {
	f, err := os.CreateTemp(dir.Name(), ".pending-*")
	if err != nil {
		return err
	}
	if err = json.NewEncoder(f).Encode(next); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
		return err
	}
	// A failed sync is an unknown outcome; the caller must re-observe.
	return dir.Sync()
}
