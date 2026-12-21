package httpapi

import (
	"context"
	"testing"

	"github.com/theo-bnts/aiosources/internal/aiosources"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store"
)

func testPrivateInstallation(t testing.TB, ctx context.Context, s *aiosources.Service) (string, error) {
	t.Helper()
	grant, err := s.DB.Sharing.CreateShare(ctx, model.ShareInput{Format: "stremio", Name: "Test installation", Enabled: true, Scope: "all", Fields: store.CatalogFields(), StreamPreferences: &model.StreamPreferences{Mode: "all"}})
	if err != nil {
		t.Fatal(err)
	}
	return "s1." + grant.Share.ID + "." + grant.Password, nil
}
