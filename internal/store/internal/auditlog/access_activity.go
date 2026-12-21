package auditlog

import (
	"context"
	"regexp"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
)

var securityTarget = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func isAccessActivityKind(action string) bool {
	switch action {
	case "security.trusted_user_changed", "security.trusted_user_deleted", "security.public_credentials_changed",
		"security.public_catalog_enabled", "security.public_catalog_disabled", "security.public_catalog_permissions_changed",
		"security.trusted_catalog_permissions_changed",
		"security.public_stremio_enabled", "security.public_stremio_disabled", "security.public_trending_enabled",
		"security.public_seeders_enabled", "security.public_seeders_disabled",
		"security.public_trending_disabled", "security.public_search_enabled",
		"security.public_search_disabled", "security.session_revoked", "security.sessions_revoked",
		"security.public_torznab_enabled", "security.public_torznab_disabled", "security.public_access_enabled",
		"security.public_access_disabled", "share.created", "share.permissions_changed", "share.rotated", "share.revoked",
		"stremio.created", "stremio.permissions_changed", "stremio.rotated", "stremio.revoked",
		"torznab.created", "torznab.permissions_changed", "torznab.rotated", "torznab.revoked":
		return true
	default:
		return false
	}
}

func validAccessActivity(action, targetID string) bool {
	return securityTarget.MatchString(targetID) && isAccessActivityKind(action)
}

func RecordAccessTx(ctx context.Context, tx pgx.Tx, kind, subjectID string) error {
	if !validAccessActivity(kind, subjectID) {
		return model.ErrInvalid
	}
	return RecordTx(ctx, tx, "info", kind, "", "", "", nil)
}
