package store

import (
	"context"
	"crypto/subtle"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/auditlog"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

var ErrAuthentication = errors.New("authentication failed")
var ErrSecurityLimit = errors.New("security limit reached")

// SessionReplacements contains only hashes of cookies held by the signing-in
// browser. Replacement commits with the new session, including across roles.
type SessionReplacements struct {
	Administrator []byte
	Trusted       []byte
}

func (r SessionReplacements) valid() bool {
	return (len(r.Administrator) == 0 || len(r.Administrator) == 32) && (len(r.Trusted) == 0 || len(r.Trusted) == 32)
}

func replaceSessionsTx(ctx context.Context, tx pgx.Tx, replaced SessionReplacements) error {
	if len(replaced.Administrator) == 32 {
		if _, err := tx.Exec(ctx, `DELETE FROM aiosources.admin_sessions WHERE token_hash=$1`, replaced.Administrator); err != nil {
			return postgres.Wrap("replace administrator session", err)
		}
	}
	if len(replaced.Trusted) == 32 {
		if _, err := tx.Exec(ctx, `DELETE FROM aiosources.trusted_sessions WHERE token_hash=$1`, replaced.Trusted); err != nil {
			return postgres.Wrap("replace trusted session", err)
		}
	}
	return nil
}

type SecuritySessionCreate struct {
	ID        string
	TokenHash []byte
	UserAgent string
	ExpiresAt time.Time
	Replaces  SessionReplacements
}

// AdminSessionRecord captures an active administrator session so a full
// database restore can keep the operator signed in while discarding stale
// sessions from the backup archive.
type AdminSessionRecord struct {
	ID         string
	TokenHash  []byte
	UserAgent  string
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
}

func (s *Store) AdminSessionSnapshot(ctx context.Context, id string) (AdminSessionRecord, error) {
	var record AdminSessionRecord
	err := s.pool.QueryRow(ctx, `SELECT id,token_hash,user_agent,created_at,last_seen_at,expires_at
 FROM aiosources.admin_sessions WHERE id=$1 AND expires_at>now()`, id).Scan(
		&record.ID, &record.TokenHash, &record.UserAgent, &record.CreatedAt, &record.LastSeenAt, &record.ExpiresAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return record, ErrAuthentication
	}
	return record, postgres.Wrap("snapshot administrator session", err)
}

// SyncRestoredAdminAuth aligns the restored database with the running server's
// configured administrator password verifier and keeps only the calling
// administrator's active session. Revocation counters never go back to the
// backup, where a revoked connection link would become valid again.
func (s *Store) SyncRestoredAdminAuth(ctx context.Context, passwordHash []byte, active *AdminSessionRecord) error {
	if len(passwordHash) == 0 {
		return model.ErrInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin restored authentication sync", err)
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, `UPDATE aiosources.admin_security SET password_hash=$1 WHERE singleton`, passwordHash); err != nil {
		return postgres.Wrap("sync administrator verifier", err)
	}
	if _, err = tx.Exec(ctx, `DELETE FROM aiosources.admin_sessions`); err != nil {
		return postgres.Wrap("clear restored administrator sessions", err)
	}
	if active != nil && active.ID != "" && len(active.TokenHash) == 32 && active.ExpiresAt.After(time.Now()) {
		if _, err = tx.Exec(ctx, `INSERT INTO aiosources.admin_sessions(id,token_hash,user_agent,created_at,last_seen_at,expires_at)
 VALUES($1,$2,$3,$4,$5,$6)`, active.ID, active.TokenHash, active.UserAgent, active.CreatedAt, active.LastSeenAt, active.ExpiresAt); err != nil {
			return postgres.Wrap("preserve calling administrator session", err)
		}
	}
	if _, err = tx.Exec(ctx, `DELETE FROM aiosources.trusted_sessions;
UPDATE aiosources.trusted_users u SET generation=GREATEST(u.generation,previous.generation)
 FROM `+restoreBackupSchema+`.trusted_users previous WHERE previous.id=u.id;
UPDATE aiosources.aio_public_access a SET generation=GREATEST(a.generation,previous.generation),
 torznab_generation=GREATEST(a.torznab_generation,previous.torznab_generation),
 stremio_generation=GREATEST(a.stremio_generation,previous.stremio_generation),
 catalog_generation=GREATEST(a.catalog_generation,previous.catalog_generation)
 FROM `+restoreBackupSchema+`.aio_public_access previous WHERE a.singleton AND previous.singleton`); err != nil {
		return postgres.Wrap("keep revoked access after a restore", err)
	}
	return postgres.Wrap("commit restored authentication sync", tx.Commit(ctx))
}

// InitializeAdminPassword keeps bcrypt's random salt stable across restarts.
// A real configured-password change invalidates all established sessions.
func (s *Store) InitializeAdminPassword(ctx context.Context, password string, candidate []byte) ([]byte, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, postgres.Wrap("initialize authentication", err)
	}
	defer postgres.Rollback(tx)
	var stored []byte
	if err = tx.QueryRow(ctx, `SELECT password_hash FROM aiosources.admin_security WHERE singleton FOR UPDATE`).Scan(&stored); err != nil {
		return nil, postgres.Wrap("read authentication verifier", err)
	}
	if stored == nil || bcrypt.CompareHashAndPassword(stored, []byte(password)) != nil {
		if _, err = tx.Exec(ctx, `UPDATE aiosources.admin_security SET password_hash=$1 WHERE singleton`, candidate); err != nil {
			return nil, postgres.Wrap("update authentication verifier", err)
		}
		if _, err = tx.Exec(ctx, `DELETE FROM aiosources.admin_sessions`); err != nil {
			return nil, postgres.Wrap("invalidate authentication sessions", err)
		}
		if stored != nil {
			if err = auditlog.RecordAccessTx(ctx, tx, "security.sessions_revoked", "administrator"); err != nil {
				return nil, err
			}
		}
		stored = candidate
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, postgres.Wrap("initialize authentication", err)
	}
	return stored, nil
}

// CreateAdminSession serializes password changes and session creation. A stale
// application process cannot create a session after the password is replaced.
func (s *Store) CreateAdminSession(ctx context.Context, passwordHash []byte, next *SecuritySessionCreate) error {
	if next != nil && !next.Replaces.valid() {
		return model.ErrInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin sign-in", err)
	}
	defer postgres.Rollback(tx)
	var configuredHash []byte
	if err = tx.QueryRow(ctx, `SELECT password_hash FROM aiosources.admin_security WHERE singleton FOR UPDATE`).Scan(&configuredHash); err != nil {
		return postgres.Wrap("read authentication verifier", err)
	}
	if subtle.ConstantTimeCompare(configuredHash, passwordHash) != 1 {
		return ErrAuthentication
	}
	if _, err = tx.Exec(ctx, `DELETE FROM aiosources.admin_sessions WHERE expires_at<=now()`); err != nil {
		return postgres.Wrap("expire sessions", err)
	}
	if next != nil {
		if err = replaceSessionsTx(ctx, tx, next.Replaces); err != nil {
			return err
		}
		var count int
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM aiosources.admin_sessions`).Scan(&count); err != nil {
			return postgres.Wrap("count sessions", err)
		}
		var limit int
		if err := tx.QueryRow(ctx, `SELECT (values->>'session_limit')::int FROM aiosources.runtime_settings WHERE section='security'`).Scan(&limit); err != nil {
			return postgres.Wrap("read session limit", err)
		}
		if count >= limit {
			return ErrSecurityLimit
		}
		userAgent := next.UserAgent
		if !utf8.ValidString(userAgent) {
			userAgent = "Other browser / Unknown OS"
		} else {
			userAgent = truncateUTF8(userAgent, 100)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO aiosources.admin_sessions(id,token_hash,user_agent,expires_at) VALUES($1,$2,$3,$4)`, next.ID, next.TokenHash, userAgent, next.ExpiresAt); err != nil {
			return postgres.Wrap("create session", err)
		}
	}
	return postgres.Wrap("commit security operation", tx.Commit(ctx))
}

func (s *Store) AdminSession(ctx context.Context, tokenHash []byte, passwordHash []byte) (model.AdminSession, error) {
	var value model.AdminSession
	// Updating at minute granularity keeps an accurate bounded last-seen value
	// without writing a session row for every polling request.
	err := s.pool.QueryRow(ctx, `WITH valid AS (
 SELECT id FROM aiosources.admin_sessions WHERE token_hash=$1 AND expires_at>now()
 AND EXISTS(SELECT 1 FROM aiosources.admin_security WHERE singleton AND password_hash=$2)
), touched AS (
 UPDATE aiosources.admin_sessions SET last_seen_at=now() WHERE id IN(SELECT id FROM valid) AND last_seen_at<now()-interval '1 minute'
) SELECT id,user_agent,created_at,last_seen_at,expires_at FROM aiosources.admin_sessions WHERE id IN(SELECT id FROM valid)`, tokenHash, passwordHash).Scan(&value.ID, &value.UserAgent, &value.CreatedAt, &value.LastSeenAt, &value.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return value, ErrAuthentication
	}
	return value, postgres.Wrap("read session", err)
}

func (s *Store) ListAdminSessions(ctx context.Context, currentID string) ([]model.AdminSession, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,user_agent,created_at,last_seen_at,expires_at,id=$1 FROM aiosources.admin_sessions WHERE expires_at>now() ORDER BY (id=$1) DESC,last_seen_at DESC,created_at DESC,id DESC`, currentID)
	if err != nil {
		return nil, postgres.Wrap("list sessions", err)
	}
	defer rows.Close()
	values := make([]model.AdminSession, 0)
	for rows.Next() {
		var value model.AdminSession
		if err = rows.Scan(&value.ID, &value.UserAgent, &value.CreatedAt, &value.LastSeenAt, &value.ExpiresAt, &value.Current); err != nil {
			return nil, postgres.Wrap("read sessions", err)
		}
		values = append(values, value)
	}
	return values, postgres.Wrap("list sessions", rows.Err())
}

func (s *Store) RevokeAdminSessions(ctx context.Context, currentID, targetID string, others bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin session revocation", err)
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, `SELECT singleton FROM aiosources.admin_security WHERE singleton FOR UPDATE`); err != nil {
		return postgres.Wrap("lock security state", err)
	}
	var valid bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.admin_sessions WHERE id=$1 AND expires_at>now())`, currentID).Scan(&valid); err != nil {
		return postgres.Wrap("verify session", err)
	}
	if !valid {
		return ErrAuthentication
	}
	action := "security.session_revoked"
	if others {
		action = "security.sessions_revoked"
		targetID = currentID
		_, err = tx.Exec(ctx, `DELETE FROM aiosources.admin_sessions WHERE id<>$1`, currentID)
	} else {
		var id string
		err = tx.QueryRow(ctx, `DELETE FROM aiosources.admin_sessions WHERE id=$1 RETURNING id`, targetID).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return model.ErrNotFound
		}
	}
	if err != nil {
		return postgres.Wrap("revoke sessions", err)
	}
	if err = auditlog.RecordAccessTx(ctx, tx, action, targetID); err != nil {
		return err
	}
	return postgres.Wrap("commit session revocation", tx.Commit(ctx))
}

const recordSecurityAttemptSQL = `INSERT INTO aiosources.security_attempts(bucket,window_start,attempts) VALUES($1,now(),1)
 ON CONFLICT(bucket) DO UPDATE SET window_start=CASE WHEN security_attempts.window_start<=now()-interval '1 minute' THEN now() ELSE security_attempts.window_start END,
 attempts=CASE WHEN security_attempts.window_start<=now()-interval '1 minute' THEN 1 ELSE LEAST(security_attempts.attempts+1,1000000) END RETURNING attempts`

// signInLimit names a counter shared by several clients and the setting that
// bounds it.
type signInLimit struct{ bucket, setting string }

// AllowSecurityAttempt applies durable administrator sign-in limits across
// replicas. Client identifiers are domain-separated hashes, not raw addresses.
func (s *Store) AllowSecurityAttempt(ctx context.Context, clientHash string) (bool, error) {
	return s.allowSignInAttempt(ctx, "security", "client-"+clientHash,
		signInLimit{"administrator", "login_global_per_minute"})
}

func (s *Store) AllowTrustedSecurityAttempt(ctx context.Context, clientHash, accountHash string) (bool, error) {
	return s.allowSignInAttempt(ctx, "trusted_security", "trusted-client-"+clientHash,
		signInLimit{"trusted-account-" + accountHash, "login_account_per_minute"},
		signInLimit{"trusted", "login_global_per_minute"})
}

func (s *Store) allowSignInAttempt(ctx context.Context, section, client string, shared ...signInLimit) (bool, error) {
	policy, err := s.Runtime.RuntimeValues(ctx, section)
	if err != nil {
		return false, err
	}
	var allowed bool
	err = postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		return postgres.WithTx(ctx, s.pool, "authentication limit", func(tx pgx.Tx) error {
			var own int
			if err := tx.QueryRow(ctx, recordSecurityAttemptSQL, client).Scan(&own); err != nil {
				return postgres.Wrap("apply authentication limit", err)
			}
			allowed = own <= policy["login_per_minute"]
			for _, limit := range shared {
				if !allowed {
					break
				}
				var count int
				if err := tx.QueryRow(ctx, recordSecurityAttemptSQL, limit.bucket).Scan(&count); err != nil {
					return postgres.Wrap("apply authentication limit", err)
				}
				// Anyone can exhaust a shared limit. It never refuses the first
				// attempt of an address, or strangers could lock the owner out.
				allowed = own == 1 || count <= policy[limit.setting]
			}
			_, err := tx.Exec(ctx, `DELETE FROM aiosources.security_attempts WHERE window_start<now()-interval '10 minutes'`)
			return postgres.Wrap("expire authentication limits", err)
		})
	})
	return allowed && err == nil, err
}
