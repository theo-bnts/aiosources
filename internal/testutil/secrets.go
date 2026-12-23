package testutil

import (
	"context"

	"github.com/theo-bnts/aiosources/internal/model"
)

type secretStore interface {
	ListSecrets(context.Context) ([]model.SecretInfo, error)
	DeleteSecretAtRevision(context.Context, string, int64) error
}

// DeleteSecret deletes the current revision of a saved secret, as an
// administrator who just opened the list does.
func DeleteSecret(ctx context.Context, db secretStore, name string) error {
	secrets, err := db.ListSecrets(ctx)
	if err != nil {
		return err
	}
	for _, secret := range secrets {
		if secret.Name == name {
			return db.DeleteSecretAtRevision(ctx, name, secret.Revision)
		}
	}
	return model.ErrNotFound
}
