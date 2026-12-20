package postgres

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
)

func LockSecretReferences(ctx context.Context, tx pgx.Tx, names []string, missingErr error, operation string) error {
	sorted := slices.Clone(names)
	slices.Sort(sorted)
	for _, name := range slices.Compact(sorted) {
		if name == "" {
			continue
		}
		var locked string
		err := tx.QueryRow(ctx, "SELECT name FROM aiosources.secrets WHERE name=$1 FOR KEY SHARE", name).Scan(&locked)
		if errors.Is(err, pgx.ErrNoRows) && missingErr != nil {
			return missingErr
		}
		if err != nil {
			return Wrap(operation, err)
		}
	}
	return nil
}
