package store

import (
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestTrustedCatalogTracksChangesWithoutPublicAccess(t *testing.T) {
	ctx, db := sharingDatabase(t)
	user, err := db.SaveTrustedUser(ctx, model.TrustedUser{Email: "reader@example.invalid", Enabled: true, TrustedPermissions: model.TrustedPermissions{CatalogEnabled: true}}, "opaque-hash")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.pool.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('example','one','{"title":"Example title"}')`); err != nil {
		t.Fatal(err)
	}
	grant := model.PublicCatalogGrant{Trusted: &model.TrustedGrant{UserID: user.ID, Generation: user.Generation}}
	first, _, err := db.PublicCatalogPage(ctx, grant, CatalogPageRequest{})
	if err != nil || len(first.Items) != 1 || first.Checkpoint == "" {
		t.Fatal("trusted snapshot unavailable", err)
	}
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.torrents SET fields='{"title":"Updated example"}' WHERE provider_id='example'`); err != nil {
		t.Fatal(err)
	}
	changes, _, err := db.PublicCatalogPage(ctx, grant, CatalogPageRequest{Checkpoint: first.Checkpoint})
	if err != nil || changes.Mode != "incremental" || len(changes.Items) != 1 || changes.Items[0].Fields["title"] != "Updated example" {
		t.Fatal("trusted-only sync lost a change", changes, err)
	}
	user.Enabled = false
	if _, err = db.SaveTrustedUser(ctx, user, ""); err != nil {
		t.Fatal(err)
	}
	var tracking bool
	if err = db.pool.QueryRow(ctx, `SELECT enabled FROM aiosources.catalog_tracking`).Scan(&tracking); err != nil || tracking {
		t.Fatal("revoked trusted catalog retained tracking", err)
	}
}

func TestTrendingAccessLogsChanges(t *testing.T) {
	ctx, db := sharingDatabase(t)
	access, err := db.PublicAccess(ctx)
	if err != nil || !access.TrendingEnabled {
		t.Fatalf("expected fresh baseline trending_enabled=true, got %+v err=%v", access, err)
	}
	access.TrendingEnabled = false
	if err = db.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	access, _ = db.PublicAccess(ctx)
	access.TrendingEnabled = true
	if err = db.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	var messages []string
	rows, err := db.pool.Query(ctx, `SELECT message FROM aiosources.activity_logs WHERE kind IN ('security.public_trending_disabled','security.public_trending_enabled') ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var message string
		if err = rows.Scan(&message); err != nil {
			t.Fatal(err)
		}
		messages = append(messages, message)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	if strings.Join(messages, "|") != "Public Trending disabled|Public Trending enabled" {
		t.Fatalf("unexpected trending audit log messages: %v", messages)
	}
}

func TestSeederPermissionsUpgrade(t *testing.T) {
	ctx, db := releasedDatabase(t, 117)
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.trusted_users(id,email,password_hash,enabled,permissions,revision,generation) VALUES
		('reader','reader@example.invalid','opaque',true,'{"search_enabled":true,"catalog_enabled":false}',7,4)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	user, err := db.TrustedUser(ctx, model.TrustedGrant{UserID: "reader", Generation: 4})
	if err != nil || !user.SeedersEnabled || !user.SearchEnabled || user.CatalogEnabled || user.Revision != 7 {
		t.Fatalf("upgraded trusted permissions: %+v %v", user, err)
	}
	access, err := db.PublicAccess(ctx)
	if err != nil || !access.SeedersEnabled || access.Enabled {
		t.Fatalf("upgraded public permissions: %+v %v", access, err)
	}
	access.SeedersEnabled = false
	if err := db.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	updated, err := db.PublicAccess(ctx)
	if err != nil || updated.SeedersEnabled || updated.Generation != access.Generation {
		t.Fatalf("changed other access or lost seeder setting: %+v %v", updated, err)
	}
}
