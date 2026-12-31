package replay

import (
	"context"
	"errors"
)

// Snapshotter saves an isolated image at a completed command boundary.
// A token belongs to one adapter, can be restored repeatedly until Release,
// and must include all hidden state needed for deterministic continuation.
// Release must work even when the exploration context was canceled.
type Snapshotter[S any] interface {
	Save(context.Context) (S, error)
	Restore(context.Context, S) error
	Release(context.Context, S) error
}

// SnapshotAdapter is opt-in. Adapters without snapshots can use Distinguish.
type SnapshotAdapter[T, S any] interface {
	Adapter[T]
	Snapshotter[S]
}

// ErrSnapshotDrift means a restored branch disagreed with an independent
// fresh run. This alone is not a product violation.
var ErrSnapshotDrift = errors.New("SNAPSHOT_DRIFT")

// RefineOptions bounds reusable concrete realizations in addition to the
// prefix, suffix, run and contrast limits used by Distinguish.
type RefineOptions struct {
	HistoryOptions
	MaxSnapshots      int
	MaxConcretePerRow int
}

// RefineResult reports actual work including independently confirmed paths.
// No split is inconclusive, even after a complete bounded search.
type RefineResult struct {
	HistoryResult
	Saves         int `json:"saves"`
	Restores      int `json:"restores"`
	Releases      int `json:"releases"`
	Confirmations int `json:"confirmations"`
}
