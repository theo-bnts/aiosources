package store

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/sharing"
)

// CatalogQuotaError is safe to expose: it contains no credential or share data.
type CatalogQuotaError struct {
	RetryAfter int
	Concurrent bool
}

func (e *CatalogQuotaError) Error() string {
	if e.Concurrent {
		return "Too many active catalogue downloads; retry after an active download finishes"
	}
	return "Catalogue request limit reached; retry after the indicated delay"
}

// CatalogDownload is the admission lease shared by catalog, Torznab and
// named Stremio access. Keeping it separate from generation lets HTTP callers
// retain the durable lease until the complete response has been flushed. It
// never retains the password. Close is safe to call after cancellation and more
// than once; crashed instances leave only a short, expiring lease.
type CatalogDownload struct {
	store     *Store
	id        string
	shareID   string
	revision  int64
	format    string
	deadline  time.Time
	closeOnce sync.Once
	closeErr  error
}

func (d *CatalogDownload) Deadline() time.Time { return d.deadline }

func (s *Store) BeginCatalogDownload(ctx context.Context, shareID, password string) (*CatalogDownload, error) {
	return s.beginShareRequest(ctx, shareID, password, "catalog")
}

func (s *Store) BeginTorznabRequest(ctx context.Context, shareID, password string) (*CatalogDownload, error) {
	return s.beginShareRequest(ctx, shareID, password, "torznab")
}

func (s *Store) beginShareRequest(ctx context.Context, shareID, password, format string) (*CatalogDownload, error) {
	timeout, err := s.Runtime.ConnectionTimeout(ctx, format)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(password)
	if err != nil || len(decoded) != 32 || len(password) != 43 || len(shareID) > 128 {
		return nil, ErrCatalogAuthentication
	}
	var hash []byte
	var enabled, unexpired bool
	candidate := sharing.SharingPasswordHash(shareID, password)
	// Unauthenticated requests must never queue for a recipient's row lock.
	// A normal MVCC read can reject them while an active download holds it.
	err = s.pool.QueryRow(ctx, `SELECT password_hash,enabled,expires_at IS NULL OR expires_at>clock_timestamp() FROM aiosources.shares WHERE id=$1 AND format=$2`, shareID, format).Scan(&hash, &enabled, &unexpired)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrCatalogAuthentication
	}
	if err != nil {
		return nil, postgres.Wrap("verify catalogue credentials", err)
	}
	if subtle.ConstantTimeCompare(hash, candidate[:]) != 1 || !enabled || !unexpired {
		return nil, ErrCatalogAuthentication
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, postgres.Wrap("begin catalogue admission", err)
	}
	defer postgres.Rollback(tx)
	var revision int64
	var requests, concurrent int
	var preferencesJSON []byte
	var now time.Time
	// Recheck under the lock: rotation, revocation and expiry may have changed
	// since the first read. Admissions and quota changes remain atomic.
	err = tx.QueryRow(ctx, `SELECT password_hash,enabled,expires_at IS NULL OR expires_at>clock_timestamp(),revision,requests_per_minute,max_concurrent_downloads,torznab_preferences,clock_timestamp() FROM aiosources.shares WHERE id=$1 AND format=$2 FOR UPDATE`, shareID, format).Scan(&hash, &enabled, &unexpired, &revision, &requests, &concurrent, &preferencesJSON, &now)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrCatalogAuthentication
	}
	if err != nil {
		return nil, postgres.Wrap("authorize catalogue admission", err)
	}
	if subtle.ConstantTimeCompare(hash, candidate[:]) != 1 || !enabled || !unexpired {
		return nil, ErrCatalogAuthentication
	}
	if format == "torznab" {
		var preferences model.TorznabPreferences
		if json.Unmarshal(preferencesJSON, &preferences) != nil || !preferences.Valid() {
			return nil, model.ErrInvalid
		}
		if preferences.ResponseSeconds > 0 {
			timeout = min(timeout, time.Duration(preferences.ResponseSeconds)*time.Second)
			deadline = time.Now().Add(timeout)
		}
	}
	if requests > 0 || concurrent > 0 {
		var recent, active int
		var firstRequest, firstLease *time.Time
		err = tx.QueryRow(ctx, `WITH expired AS (
 DELETE FROM aiosources.share_requests WHERE share_id=$1 AND requested_at<=$2 AND (lease_until IS NULL OR lease_until<=$3) RETURNING id
)
SELECT count(*) FILTER (WHERE requested_at>$2),count(*) FILTER (WHERE lease_until>$3),min(requested_at) FILTER (WHERE requested_at>$2),min(lease_until) FILTER (WHERE lease_until>$3)
FROM aiosources.share_requests WHERE share_id=$1 AND id NOT IN (SELECT id FROM expired)`, shareID, now.Add(-time.Minute), now).Scan(&recent, &active, &firstRequest, &firstLease)
		if err != nil {
			return nil, postgres.Wrap("read catalogue admission", err)
		}
		requestLimited := requests > 0 && recent >= requests
		concurrencyLimited := concurrent > 0 && active >= concurrent
		if requestLimited || concurrencyLimited {
			retry := 1
			if requestLimited && firstRequest != nil {
				retry = max(retry, int(math.Ceil(firstRequest.Add(time.Minute).Sub(now).Seconds())))
			}
			if concurrencyLimited && firstLease != nil {
				retry = max(retry, int(math.Ceil(firstLease.Sub(now).Seconds())))
			}
			return nil, &CatalogQuotaError{RetryAfter: retry, Concurrent: concurrencyLimited}
		}
	}
	id, err := postgres.NewID()
	if err != nil {
		return nil, err
	}
	if format == "stremio" {
		if _, err := tx.Exec(ctx, `WITH ins AS (
 INSERT INTO aiosources.share_requests(id,share_id,requested_at,lease_until) VALUES($1,$2,$3,$4) RETURNING share_id
)
UPDATE aiosources.shares SET last_access_at=clock_timestamp() WHERE id=(SELECT share_id FROM ins)`, id, shareID, now, now.Add(timeout+5*time.Second)); err != nil {
			return nil, postgres.Wrap("reserve Stremio download", err)
		}
	} else {
		if _, err := tx.Exec(ctx, `INSERT INTO aiosources.share_requests(id,share_id,requested_at,lease_until) VALUES($1,$2,$3,$4)`, id, shareID, now, now.Add(timeout+5*time.Second)); err != nil {
			return nil, postgres.Wrap("reserve catalogue download", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, postgres.Wrap("commit catalogue admission", err)
	}
	return &CatalogDownload{store: s, id: id, shareID: shareID, revision: revision, format: format, deadline: deadline}, nil
}

// Validate must run after encoding and immediately before sending a response.
// It also rejects a download admitted before expiry or a concurrent policy
// change, so admission is not a capability that bypasses current permissions.
func (d *CatalogDownload) Validate(ctx context.Context) error {
	ctx, cancel := context.WithDeadline(ctx, d.deadline)
	defer cancel()
	var allowed bool
	err := d.store.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.shares s JOIN aiosources.share_requests r ON r.share_id=s.id WHERE s.id=$1 AND s.enabled AND s.revision=$2 AND (s.expires_at IS NULL OR s.expires_at>clock_timestamp()) AND r.id=$3 AND r.lease_until>clock_timestamp())`, d.shareID, d.revision, d.id).Scan(&allowed)
	if err != nil {
		return postgres.Wrap("validate catalogue delivery", err)
	}
	if !allowed {
		return ErrCatalogAuthentication
	}
	return nil
}

func (d *CatalogDownload) Close() error {
	d.closeOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, err := d.store.pool.Exec(ctx, `UPDATE aiosources.share_requests SET lease_until=NULL WHERE id=$1 AND share_id=$2`, d.id, d.shareID)
		d.closeErr = postgres.Wrap("release catalogue download", err)
	})
	return d.closeErr
}
