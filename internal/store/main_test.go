package store

import (
	"context"
	"testing"

	"github.com/theo-bnts/aiosources/internal/testutil"
)

func TestMain(m *testing.M) {
	defer testutil.DropTemplate()
	m.Run()
}

// migratedDatabase mirrors storetest.NewDatabase, which this package cannot
// import without a cycle. Migration tests use testutil.NewDatabase instead.
func migratedDatabase(t testing.TB) (context.Context, string) {
	t.Helper()
	return testutil.NewMigratedDatabase(t, func(ctx context.Context, databaseURL string) error {
		db, err := Open(ctx, databaseURL)
		if err != nil {
			return err
		}
		defer db.Close()
		return db.Migrate(ctx)
	})
}
