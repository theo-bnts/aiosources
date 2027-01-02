// Package storetest supplies databases and defaults to tests outside the store.
package storetest

import (
	"context"
	"testing"

	"github.com/theo-bnts/aiosources/internal/store"
	"github.com/theo-bnts/aiosources/internal/testutil"
)

// NewDatabase returns an isolated database at the latest schema version. The
// calling package needs a TestMain that defers testutil.DropTemplate.
func NewDatabase(t testing.TB) (context.Context, string) {
	t.Helper()
	return testutil.NewMigratedDatabase(t, func(ctx context.Context, databaseURL string) error {
		db, err := store.Open(ctx, databaseURL)
		if err != nil {
			return err
		}
		defer db.Close()
		return db.Migrate(ctx)
	})
}
