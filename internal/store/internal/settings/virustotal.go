package settings

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/auditlog"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func (s *Connections) VirusTotalSettingsCached(ctx context.Context) (model.VirusTotalSettings, error) {
	value, err := s.virustotalCache.Get(ctx, time.Second, s.VirusTotalSettings)
	if err != nil {
		return model.VirusTotalSettings{}, err
	}
	return cloneVirusTotalSettings(value), nil
}

func (s *Connections) VirusTotalSettings(ctx context.Context) (model.VirusTotalSettings, error) {
	var out model.VirusTotalSettings
	var overridesRaw, categoriesRaw []byte
	err := s.pool.QueryRow(ctx, `SELECT revision,enabled,api_key_secret,max_file_mib,requests_per_minute,daily_limit,monthly_limit,cache_hours,allow_admin,allow_trusted,allow_public,user_overrides,categories FROM aiosources.virustotal_settings WHERE singleton`).Scan(
		&out.Revision, &out.Enabled, &out.APIKeySecret, &out.MaxFileMiB, &out.RequestsPerMinute,
		&out.DailyLimit, &out.MonthlyLimit, &out.CacheHours, &out.AllowAdmin, &out.AllowTrusted,
		&out.AllowPublic, &overridesRaw, &categoriesRaw,
	)
	if err != nil {
		return out, postgres.Wrap("read VirusTotal settings", err)
	}
	if json.Unmarshal(overridesRaw, &out.UserOverrides) != nil || json.Unmarshal(categoriesRaw, &out.Categories) != nil {
		return model.VirusTotalSettings{}, errors.New("Stored VirusTotal settings are invalid")
	}
	if out.UserOverrides == nil {
		out.UserOverrides = map[string]string{}
	}
	if out.Categories == nil {
		out.Categories = []string{}
	}
	if out.Validate() != nil {
		return model.VirusTotalSettings{}, errors.New("Stored VirusTotal settings are invalid")
	}
	return out, nil
}

func (s *Connections) UpdateVirusTotalSettings(ctx context.Context, input model.VirusTotalSettings) error {
	if input.UserOverrides == nil {
		input.UserOverrides = map[string]string{}
	}
	cleaned := make(map[string]string, len(input.UserOverrides))
	for userID, mode := range input.UserOverrides {
		if mode != "" {
			cleaned[userID] = mode
		}
	}
	input.UserOverrides = cleaned
	if input.Categories == nil {
		input.Categories = []string{}
	}
	if err := input.Validate(); err != nil {
		return err
	}
	overridesRaw, err := json.Marshal(input.UserOverrides)
	if err != nil {
		return model.ErrInvalid
	}
	categoriesRaw, err := json.Marshal(input.Categories)
	if err != nil {
		return model.ErrInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin VirusTotal settings update", err)
	}
	defer postgres.Rollback(tx)
	var revision int64
	if err := tx.QueryRow(ctx, `SELECT revision FROM aiosources.virustotal_settings WHERE singleton FOR UPDATE`).Scan(&revision); err != nil {
		return postgres.Wrap("lock VirusTotal settings", err)
	}
	if revision != input.Revision {
		return model.ErrConflict
	}
	if input.APIKeySecret != "" {
		if err := postgres.LockSecretReferences(ctx, tx, []string{input.APIKeySecret}, model.ErrInvalid, "lock VirusTotal API key secret"); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE aiosources.virustotal_settings SET revision=revision+1,enabled=$1,api_key_secret=$2,max_file_mib=$3,requests_per_minute=$4,daily_limit=$5,monthly_limit=$6,cache_hours=$7,allow_admin=$8,allow_trusted=$9,allow_public=$10,user_overrides=$11,categories=$12 WHERE singleton`,
		input.Enabled, input.APIKeySecret, input.MaxFileMiB, input.RequestsPerMinute,
		input.DailyLimit, input.MonthlyLimit, input.CacheHours, input.AllowAdmin,
		input.AllowTrusted, input.AllowPublic, overridesRaw, categoriesRaw,
	); err != nil {
		return postgres.Wrap("update VirusTotal settings", err)
	}
	if err := auditlog.RecordTx(ctx, tx, "info", "security.virustotal_settings_changed", "", "", "", nil); err != nil {
		return err
	}
	if err := postgres.Notify(ctx, tx); err != nil {
		return postgres.Wrap("notify VirusTotal settings update", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return postgres.Wrap("commit VirusTotal settings update", err)
	}
	s.virustotalCache.Invalidate()
	return nil
}

func (s *Connections) VirusTotalQuotaUsage(ctx context.Context, now time.Time) (dailyUsed, monthlyUsed int, cooldownUntil *time.Time, cooldownReason string, cachedCount int64, err error) {
	utc := now.UTC()
	dayKey := utc.Format("2006-01-02")
	monthKey := utc.Format("2006-01")
	err = s.pool.QueryRow(ctx, `SELECT
 COALESCE((SELECT used FROM aiosources.virustotal_quota_usage WHERE period_kind='day' AND period_key=$1), 0),
 COALESCE((SELECT used FROM aiosources.virustotal_quota_usage WHERE period_kind='month' AND period_key=$2), 0),
 (SELECT cooldown_until FROM aiosources.virustotal_quota_state WHERE singleton),
 COALESCE((SELECT cooldown_reason FROM aiosources.virustotal_quota_state WHERE singleton), ''),
 (SELECT count(*) FROM aiosources.virustotal_scan_cache)`, dayKey, monthKey).Scan(
		&dailyUsed, &monthlyUsed, &cooldownUntil, &cooldownReason, &cachedCount,
	)
	if err != nil {
		return 0, 0, nil, "", 0, postgres.Wrap("read VirusTotal quota usage", err)
	}
	if cooldownUntil != nil && !cooldownUntil.After(utc) {
		cooldownUntil = nil
		cooldownReason = ""
	}
	return dailyUsed, monthlyUsed, cooldownUntil, cooldownReason, cachedCount, nil
}

func (s *Connections) IncrementVirusTotalQuota(ctx context.Context, now time.Time, delta int) error {
	if delta <= 0 {
		return nil
	}
	utc := now.UTC()
	dayKey := utc.Format("2006-01-02")
	monthKey := utc.Format("2006-01")
	_, err := s.pool.Exec(ctx, `INSERT INTO aiosources.virustotal_quota_usage(period_kind,period_key,used,updated_at)
 VALUES('day',$1,$3,now()),('month',$2,$3,now())
 ON CONFLICT(period_kind,period_key) DO UPDATE SET used=aiosources.virustotal_quota_usage.used+EXCLUDED.used,updated_at=now()`, dayKey, monthKey, delta)
	return postgres.Wrap("record VirusTotal quota usage", err)
}

func (s *Connections) SetVirusTotalCooldown(ctx context.Context, until *time.Time, reason string) error {
	if len(reason) > 256 {
		reason = reason[:256]
	}
	_, err := s.pool.Exec(ctx, `UPDATE aiosources.virustotal_quota_state SET cooldown_until=$1,cooldown_reason=$2,updated_at=now() WHERE singleton`, until, reason)
	return postgres.Wrap("update VirusTotal cooldown", err)
}

// ResetVirusTotalQuota forgets the usage and pause recorded for a replaced API key.
func (s *Connections) ResetVirusTotalQuota(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `WITH cleared AS (DELETE FROM aiosources.virustotal_quota_usage)
 UPDATE aiosources.virustotal_quota_state SET cooldown_until=NULL,cooldown_reason='',updated_at=now() WHERE singleton`)
	return postgres.Wrap("reset VirusTotal quota", err)
}

// virusTotalReleaseKey keeps long file paths distinct instead of cutting them,
// so a verdict is never shown for another file of the same release.
func virusTotalReleaseKey(key string) string {
	if len(key) <= 512 {
		return key
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func (s *Connections) LookupVirusTotalCacheByRelease(ctx context.Context, releaseKey string, maxAge time.Duration) (*model.VirusTotalReport, error) {
	if releaseKey == "" || maxAge <= 0 {
		return nil, nil
	}
	cutoff := time.Now().UTC().Add(-maxAge)
	var out model.VirusTotalReport
	var statsRaw []byte
	err := s.pool.QueryRow(ctx, `SELECT sha256,filename,file_size,verdict,stats,scanned_at FROM aiosources.virustotal_scan_cache WHERE release_key=$1 AND scanned_at>$2 ORDER BY scanned_at DESC LIMIT 1`, virusTotalReleaseKey(releaseKey), cutoff).Scan(
		&out.SHA256, &out.Filename, &out.FileSize, &out.Verdict, &statsRaw, &out.ScannedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, postgres.Wrap("lookup VirusTotal cache by release", err)
	}
	if json.Unmarshal(statsRaw, &out.Stats) != nil {
		return nil, nil
	}
	out.ReportURL = "https://www.virustotal.com/gui/file/" + out.SHA256
	out.Cached = true
	return &out, nil
}

func (s *Connections) LookupVirusTotalCacheBySHA256(ctx context.Context, hash string, maxAge time.Duration) (*model.VirusTotalReport, error) {
	hash = strings.ToLower(strings.TrimSpace(hash))
	if len(hash) != 64 || maxAge <= 0 {
		return nil, nil
	}
	cutoff := time.Now().UTC().Add(-maxAge)
	var out model.VirusTotalReport
	var statsRaw []byte
	err := s.pool.QueryRow(ctx, `SELECT sha256,filename,file_size,verdict,stats,scanned_at FROM aiosources.virustotal_scan_cache WHERE sha256=$1 AND scanned_at>$2`, hash, cutoff).Scan(
		&out.SHA256, &out.Filename, &out.FileSize, &out.Verdict, &statsRaw, &out.ScannedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, postgres.Wrap("lookup VirusTotal cache by hash", err)
	}
	if json.Unmarshal(statsRaw, &out.Stats) != nil {
		return nil, nil
	}
	out.ReportURL = "https://www.virustotal.com/gui/file/" + out.SHA256
	out.Cached = true
	return &out, nil
}

func (s *Connections) SaveVirusTotalCache(ctx context.Context, report model.VirusTotalReport, releaseKey string) error {
	hash := strings.ToLower(strings.TrimSpace(report.SHA256))
	if len(hash) != 64 {
		return model.ErrInvalid
	}
	verdict := report.Verdict
	if verdict != "clean" && verdict != "suspicious" && verdict != "malicious" && verdict != "inconclusive" {
		verdict = report.Stats.Verdict()
	}
	statsRaw, err := json.Marshal(report.Stats)
	if err != nil {
		return model.ErrInvalid
	}
	scannedAt := report.ScannedAt.UTC()
	if scannedAt.IsZero() {
		scannedAt = time.Now().UTC()
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO aiosources.virustotal_scan_cache(sha256,release_key,filename,file_size,verdict,stats,scanned_at)
 VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(sha256) DO UPDATE SET
  release_key=CASE WHEN EXCLUDED.release_key<>'' THEN EXCLUDED.release_key ELSE aiosources.virustotal_scan_cache.release_key END,
  filename=CASE WHEN EXCLUDED.filename<>'' THEN EXCLUDED.filename ELSE aiosources.virustotal_scan_cache.filename END,
  file_size=CASE WHEN EXCLUDED.file_size>0 THEN EXCLUDED.file_size ELSE aiosources.virustotal_scan_cache.file_size END,
  verdict=EXCLUDED.verdict,
  stats=EXCLUDED.stats,
  scanned_at=EXCLUDED.scanned_at`,
		hash, virusTotalReleaseKey(releaseKey), model.TruncateUTF8(report.Filename, 255), max(int64(0), report.FileSize), verdict, statsRaw, scannedAt,
	)
	return postgres.Wrap("save VirusTotal scan cache", err)
}

func (s *Connections) ClearVirusTotalCache(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM aiosources.virustotal_scan_cache`)
	if err != nil {
		return 0, postgres.Wrap("clear VirusTotal scan cache", err)
	}
	return tag.RowsAffected(), nil
}
