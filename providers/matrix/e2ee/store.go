package e2ee

import (
	"context"
	"errors"
)

// ErrConflict is returned by Store.Save when another writer saved first.
var ErrConflict = errors.New("e2ee: the state was saved by another writer")

// Store persists the encryption state of one Matrix device. The host implements
// it, for example with a file or a database row. The state is opaque and
// encrypted. Use one Store for one device only.
type Store interface {
	// Load returns the saved state and its revision. It returns nil, 0, nil if
	// nothing is saved.
	Load(ctx context.Context) (state []byte, revision uint64, err error)

	// Save stores state durably as revision+1, only if the stored revision
	// still equals revision. Otherwise it returns ErrConflict. The check and
	// the write must be atomic.
	Save(ctx context.Context, state []byte, revision uint64) error
}
