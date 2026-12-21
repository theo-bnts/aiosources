package store

import (
	"context"
	"encoding/json"
	"errors"
	"net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/auditlog"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

const trustedUserColumns = "id,email,enabled,permissions,revision,generation,created_at,updated_at"

var ErrTrustedEmailConflict = errors.New("trusted account email already exists")

func scanTrustedUser(row pgx.Row, extra ...any) (model.TrustedUser, error) {
	var value model.TrustedUser
	var permissions []byte
	dest := append([]any{&value.ID, &value.Email, &value.Enabled, &permissions, &value.Revision, &value.Generation, &value.CreatedAt, &value.UpdatedAt}, extra...)
	err := row.Scan(dest...)
	if err == nil {
		err = json.Unmarshal(permissions, &value.TrustedPermissions)
	}
	return value, err
}

func NormalizeTrustedEmail(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	address, err := mail.ParseAddress(value)
	if err != nil || address.Address != value || address.Name != "" || len(value) > 254 || !strings.Contains(value, "@") {
		return "", model.ErrInvalid
	}
	for _, r := range value {
		if r < 33 || r > 126 {
			return "", model.ErrInvalid
		}
	}
	return value, nil
}

// Account throttling complements the existing per-client/global admission,
// without charging the same login twice against the global CPU protection.
func (s *Store) AllowTrustedAccountAttempt(ctx context.Context, accountHash string) (bool, error) {
	limit, err := s.Runtime.RuntimeValue(ctx, "trusted_security", "login_account_per_minute")
	if err != nil {
		return false, err
	}
	var attempts int
	err = s.pool.QueryRow(ctx, recordSecurityAttemptSQL, "trusted-account-"+accountHash).Scan(&attempts)
	return attempts <= limit, postgres.Wrap("limit trusted account authentication", err)
}

func (s *Store) TrustedUsers(ctx context.Context) ([]model.TrustedUser, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+trustedUserColumns+" FROM aiosources.trusted_users ORDER BY email,id")
	if err != nil {
		return nil, postgres.Wrap("list trusted users", err)
	}
	defer rows.Close()
	items := []model.TrustedUser{}
	for rows.Next() {
		value, err := scanTrustedUser(rows)
		if err != nil {
			return nil, postgres.Wrap("list trusted users", err)
		}
		items = append(items, value)
	}
	return items, postgres.Wrap("list trusted users", rows.Err())
}

func (s *Store) TrustedUser(ctx context.Context, grant model.TrustedGrant) (model.TrustedUser, error) {
	value, err := scanTrustedUser(s.pool.QueryRow(ctx, "SELECT "+trustedUserColumns+" FROM aiosources.trusted_users WHERE id=$1 AND generation=$2 AND enabled", grant.UserID, grant.Generation))
	if errors.Is(err, pgx.ErrNoRows) {
		return value, ErrAuthentication
	}
	return value, postgres.Wrap("authorize trusted user", err)
}

func (s *Store) TrustedLogin(ctx context.Context, email string) (model.TrustedUser, string, error) {
	var passwordHash string
	value, err := scanTrustedUser(s.pool.QueryRow(ctx, "SELECT "+trustedUserColumns+",password_hash FROM aiosources.trusted_users WHERE email=$1 AND enabled", email), &passwordHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.TrustedUser{}, "", ErrAuthentication
	}
	return value, passwordHash, postgres.Wrap("read trusted login", err)
}

func (s *Store) SaveTrustedUser(ctx context.Context, value model.TrustedUser, passwordHash string) (model.TrustedUser, error) {
	email, err := NormalizeTrustedEmail(value.Email)
	if err != nil || value.Revision < 0 {
		return model.TrustedUser{}, model.ErrInvalid
	}
	value.Email = email
	permissions, _ := json.Marshal(value.TrustedPermissions)
	needsCatalogLock := value.Enabled && value.CatalogEnabled
	if value.ID != "" {
		var curEnabled, curCatalog bool
		err := s.pool.QueryRow(ctx, `SELECT enabled, COALESCE((permissions->>'catalog_enabled')::boolean, false) FROM aiosources.trusted_users WHERE id=$1`, value.ID).Scan(&curEnabled, &curCatalog)
		if err == nil {
			needsCatalogLock = (curEnabled && curCatalog) || (value.Enabled && value.CatalogEnabled)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return model.TrustedUser{}, postgres.Wrap("read trusted user catalog policy", err)
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return model.TrustedUser{}, postgres.Wrap("begin trusted user update", err)
	}
	defer postgres.Rollback(tx)
	if needsCatalogLock {
		if err = postgres.LockCatalogPolicy(ctx, tx, "lock trusted catalog policy"); err != nil {
			return model.TrustedUser{}, err
		}
	}
	if value.ID == "" {
		if value.Revision != 0 || passwordHash == "" {
			return model.TrustedUser{}, model.ErrInvalid
		}
		value.ID, err = postgres.NewID()
		if err != nil {
			return model.TrustedUser{}, err
		}
		value, err = scanTrustedUser(tx.QueryRow(ctx, `INSERT INTO aiosources.trusted_users(id,email,password_hash,enabled,permissions) VALUES($1,$2,$3,$4,$5) RETURNING `+trustedUserColumns, value.ID, value.Email, passwordHash, value.Enabled, permissions))
	} else if needsCatalogLock {
		value, err = scanTrustedUser(tx.QueryRow(ctx, `UPDATE aiosources.trusted_users SET email=$2,password_hash=CASE WHEN $3='' THEN password_hash ELSE $3 END,enabled=$4,permissions=$5,revision=revision+1,generation=generation+1,updated_at=now() WHERE id=$1 AND revision=$6 RETURNING `+trustedUserColumns, value.ID, value.Email, passwordHash, value.Enabled, permissions, value.Revision))
	} else {
		value, err = scanTrustedUser(tx.QueryRow(ctx, `UPDATE aiosources.trusted_users SET email=$2,password_hash=CASE WHEN $3='' THEN password_hash ELSE $3 END,enabled=$4,permissions=$5,revision=revision+1,generation=generation+1,updated_at=now() WHERE id=$1 AND revision=$6 AND NOT (enabled AND COALESCE((permissions->>'catalog_enabled')::boolean,false)) RETURNING `+trustedUserColumns, value.ID, value.Email, passwordHash, value.Enabled, permissions, value.Revision))
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return model.TrustedUser{}, ErrTrustedEmailConflict
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return model.TrustedUser{}, model.ErrConflict
	}
	if err != nil {
		return model.TrustedUser{}, postgres.Wrap("save trusted user", err)
	}
	if _, err = tx.Exec(ctx, `DELETE FROM aiosources.trusted_sessions WHERE user_id=$1`, value.ID); err != nil {
		return model.TrustedUser{}, postgres.Wrap("revoke trusted user sessions", err)
	}
	if err = auditlog.RecordAccessTx(ctx, tx, "security.trusted_user_changed", value.ID); err != nil {
		return model.TrustedUser{}, err
	}
	return value, postgres.Wrap("commit trusted user", tx.Commit(ctx))
}

func (s *Store) DeleteTrustedUser(ctx context.Context, id string, revision int64) error {
	var curEnabled, curCatalog bool
	err := s.pool.QueryRow(ctx, `SELECT enabled, COALESCE((permissions->>'catalog_enabled')::boolean, false) FROM aiosources.trusted_users WHERE id=$1`, id).Scan(&curEnabled, &curCatalog)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return postgres.Wrap("read trusted user catalog policy", err)
	}
	needsCatalogLock := curEnabled && curCatalog
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin trusted user deletion", err)
	}
	defer postgres.Rollback(tx)
	if needsCatalogLock {
		if err = postgres.LockCatalogPolicy(ctx, tx, "lock trusted catalog policy"); err != nil {
			return err
		}
	}
	var tag pgconn.CommandTag
	if needsCatalogLock {
		tag, err = tx.Exec(ctx, `DELETE FROM aiosources.trusted_users WHERE id=$1 AND revision=$2`, id, revision)
	} else {
		tag, err = tx.Exec(ctx, `DELETE FROM aiosources.trusted_users WHERE id=$1 AND revision=$2 AND NOT (enabled AND COALESCE((permissions->>'catalog_enabled')::boolean,false))`, id, revision)
	}
	if err != nil {
		return postgres.Wrap("delete trusted user", err)
	}
	if tag.RowsAffected() != 1 {
		return model.ErrConflict
	}
	if _, err = tx.Exec(ctx, `DELETE FROM aiosources.release_alerts WHERE owner_type='trusted' AND owner_id=$1`, id); err != nil {
		return postgres.Wrap("delete trusted user alerts", err)
	}
	if _, err = tx.Exec(ctx, `UPDATE aiosources.network_settings SET user_routing=user_routing-$1,revision=revision+1 WHERE singleton AND user_routing ? $1`, id); err != nil {
		return postgres.Wrap("prune trusted user network routing", err)
	}
	if _, err = tx.Exec(ctx, `UPDATE aiosources.virustotal_settings SET user_overrides=user_overrides-$1,revision=revision+1 WHERE singleton AND user_overrides ? $1`, id); err != nil {
		return postgres.Wrap("prune trusted user VirusTotal override", err)
	}
	if err = auditlog.RecordAccessTx(ctx, tx, "security.trusted_user_deleted", id); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return postgres.Wrap("commit trusted user deletion", err)
	}
	s.Connections.Invalidate()
	return nil
}

func (s *Store) CreateTrustedSession(ctx context.Context, grant model.TrustedGrant, tokenHash []byte, lifetime time.Duration, replacements ...SessionReplacements) (string, time.Time, error) {
	var replaced SessionReplacements
	if len(replacements) > 1 {
		return "", time.Time{}, model.ErrInvalid
	}
	if len(replacements) == 1 {
		replaced = replacements[0]
	}
	if len(tokenHash) != 32 || lifetime <= 0 || lifetime > 365*24*time.Hour || !replaced.valid() {
		return "", time.Time{}, model.ErrInvalid
	}
	id, err := postgres.NewID()
	if err != nil {
		return "", time.Time{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", time.Time{}, postgres.Wrap("begin trusted session", err)
	}
	defer postgres.Rollback(tx)
	// Keep the administrator → account → session lock order when switching roles.
	if len(replaced.Administrator) == 32 {
		if _, err = tx.Exec(ctx, `SELECT singleton FROM aiosources.admin_security WHERE singleton FOR UPDATE`); err != nil {
			return "", time.Time{}, postgres.Wrap("lock replaced administrator session", err)
		}
	}
	// Serialize sign-ins for this account, including same-browser replacement,
	// so concurrent requests cannot exceed its cap or revive a stale generation.
	var valid bool
	err = tx.QueryRow(ctx, `SELECT enabled FROM aiosources.trusted_users WHERE id=$1 AND generation=$2 FOR UPDATE`, grant.UserID, grant.Generation).Scan(&valid)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !valid) {
		return "", time.Time{}, ErrAuthentication
	}
	if err != nil {
		return "", time.Time{}, postgres.Wrap("lock trusted account session", err)
	}
	// Keep global expiry cleanup bounded and skip rows another login or account
	// update holds. Inactive accounts must not retain obsolete sessions forever.
	if _, err = tx.Exec(ctx, `DELETE FROM aiosources.trusted_sessions WHERE token_hash IN (
 SELECT token_hash FROM aiosources.trusted_sessions WHERE expires_at<=now()
 ORDER BY expires_at,id LIMIT 1000 FOR UPDATE SKIP LOCKED)`); err != nil {
		return "", time.Time{}, postgres.Wrap("expire trusted sessions", err)
	}
	if err = replaceSessionsTx(ctx, tx, replaced); err != nil {
		return "", time.Time{}, err
	}
	var count, limit int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM aiosources.trusted_sessions WHERE user_id=$1 AND expires_at>now()`, grant.UserID).Scan(&count); err != nil {
		return "", time.Time{}, postgres.Wrap("count trusted sessions", err)
	}
	if err = tx.QueryRow(ctx, `SELECT (values->>'session_limit')::int FROM aiosources.runtime_settings WHERE section='trusted_security'`).Scan(&limit); err != nil {
		return "", time.Time{}, postgres.Wrap("read trusted session limit", err)
	}
	if count >= limit {
		return "", time.Time{}, ErrSecurityLimit
	}
	expires := time.Now().Add(lifetime)
	_, err = tx.Exec(ctx, `INSERT INTO aiosources.trusted_sessions(id,token_hash,user_id,generation,expires_at) VALUES($1,$2,$3,$4,$5)`, id, tokenHash, grant.UserID, grant.Generation, expires)
	if err != nil {
		return "", time.Time{}, postgres.Wrap("create trusted session", err)
	}
	return id, expires, postgres.Wrap("commit trusted session", tx.Commit(ctx))
}

func (s *Store) TrustedSession(ctx context.Context, tokenHash []byte) (model.TrustedUser, string, time.Time, error) {
	var id string
	var expires time.Time
	user, err := scanTrustedUser(s.pool.QueryRow(ctx, `SELECT u.id,u.email,u.enabled,u.permissions,u.revision,u.generation,u.created_at,u.updated_at,s.id,s.expires_at
 FROM aiosources.trusted_sessions s
 JOIN aiosources.trusted_users u ON u.id=s.user_id AND u.generation=s.generation AND u.enabled
 WHERE s.token_hash=$1 AND s.expires_at>now()`, tokenHash), &id, &expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.TrustedUser{}, "", expires, ErrAuthentication
	}
	return user, id, expires, postgres.Wrap("read trusted session", err)
}

func (s *Store) RevokeTrustedSession(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM aiosources.trusted_sessions WHERE id=$1`, id)
	return postgres.Wrap("revoke trusted session", err)
}
