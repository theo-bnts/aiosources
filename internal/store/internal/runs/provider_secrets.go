package runs

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func LockProviderSecrets(ctx context.Context, tx pgx.Tx, provider model.Provider) error {
	names, err := provider.SecretReferences()
	if err != nil {
		return err
	}
	return postgres.LockSecretReferences(ctx, tx, names, model.ErrInvalid, "lock collection secret")
}
