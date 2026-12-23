package store

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/runs"
)

func (s *Store) PutSecret(ctx context.Context, name string, ciphertext []byte) error {
	if name == "" || len(ciphertext) == 0 {
		return model.ErrInvalid
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO aiosources.secrets(name,ciphertext) VALUES($1,$2)
ON CONFLICT(name) DO UPDATE SET ciphertext=EXCLUDED.ciphertext,updated_at=NOW(),revision=nextval('aiosources.secret_revisions')`, name, ciphertext)
	return postgres.Wrap("store encrypted secret", err)
}

// Revision zero creates a new reference only. Positive revisions replace exactly
// the value the operator selected; a concurrent rotation cannot be overwritten.
func (s *Store) PutSecretAtRevision(ctx context.Context, name string, ciphertext []byte, revision int64) error {
	if name == "" || len(ciphertext) == 0 || revision < 0 {
		return model.ErrInvalid
	}
	statement := `INSERT INTO aiosources.secrets(name,ciphertext) VALUES($1,$2) ON CONFLICT DO NOTHING`
	args := []any{name, ciphertext}
	if revision > 0 {
		statement = `UPDATE aiosources.secrets SET ciphertext=$2,updated_at=NOW(),revision=nextval('aiosources.secret_revisions') WHERE name=$1 AND revision=$3`
		args = append(args, revision)
	}
	result, err := s.pool.Exec(ctx, statement, args...)
	if err != nil {
		return postgres.Wrap("store encrypted secret at revision", err)
	}
	if result.RowsAffected() != 1 {
		return model.ErrConflict
	}
	return nil
}

func (s *Store) Secret(ctx context.Context, name string) ([]byte, error) {
	var ciphertext []byte
	err := s.pool.QueryRow(ctx, "SELECT ciphertext FROM aiosources.secrets WHERE name=$1", name).Scan(&ciphertext)
	return ciphertext, postgres.Wrap("read encrypted secret", err)
}

func (s *Store) ListSecrets(ctx context.Context) ([]model.SecretInfo, error) {
	rows, err := s.pool.Query(ctx, "SELECT name,revision,updated_at FROM aiosources.secrets ORDER BY name")
	if err != nil {
		return nil, postgres.Wrap("list secret references", err)
	}
	defer rows.Close()
	secrets := []model.SecretInfo{}
	for rows.Next() {
		var secret model.SecretInfo
		if err := rows.Scan(&secret.Name, &secret.Revision, &secret.UpdatedAt); err != nil {
			return nil, postgres.Wrap("read secret reference", err)
		}
		secrets = append(secrets, secret)
	}
	if err := rows.Err(); err != nil {
		return nil, postgres.Wrap("list secret references", err)
	}
	return secrets, nil
}

// HasEncryptedMaterial checks whether a missing vault key would lose saved secrets.
func (s *Store) HasEncryptedMaterial(ctx context.Context) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.secrets)`).Scan(&exists)
	return exists, postgres.Wrap("inspect encrypted material", err)
}

func (s *Store) DeleteSecret(ctx context.Context, name string) error {
	return s.deleteSecret(ctx, name, nil)
}

func (s *Store) DeleteSecretAtRevision(ctx context.Context, name string, revision int64) error {
	if revision < 1 {
		return model.ErrInvalid
	}
	return s.deleteSecret(ctx, name, &revision)
}

func (s *Store) deleteSecret(ctx context.Context, name string, expected *int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin encrypted secret deletion", err)
	}
	defer postgres.Rollback(tx)
	var revision int64
	if err := tx.QueryRow(ctx, "SELECT revision FROM aiosources.secrets WHERE name=$1 FOR UPDATE", name).Scan(&revision); err != nil {
		return postgres.Wrap("lock encrypted secret", err)
	}
	if expected != nil && revision != *expected {
		return model.ErrConflict
	}
	// Admissions hold KEY SHARE until their immutable snapshot commits. This
	// separate statement sees admissions that committed while the lock waited.
	usedBy, err := secretUser(ctx, tx, name)
	if err != nil {
		return err
	}
	if usedBy != "" {
		return &model.SecretInUseError{UsedBy: usedBy}
	}
	if _, err := tx.Exec(ctx, "DELETE FROM aiosources.secrets WHERE name=$1", name); err != nil {
		return postgres.Wrap("delete encrypted secret", err)
	}
	return postgres.Wrap("commit encrypted secret deletion", tx.Commit(ctx))
}

// secretUser describes the first setting that still references a secret, or
// returns an empty string when nothing does.
func secretUser(ctx context.Context, tx pgx.Tx, name string) (string, error) {
	settings := map[string]string{
		"tmdb_secret":           "TMDB in Metadata → Videos",
		"igdb_client_id_secret": "IGDB in Metadata → Games",
		"igdb_secret":           "IGDB in Metadata → Games",
		"software_nvd_secret":   "NVD in Metadata → Software",
		"musicbrainz_secret":    "MusicBrainz in Metadata → Music",
	}
	for _, provider := range model.DebridProviders() {
		settings[provider.ID+"_secret"] = provider.Name + " in Debrid"
	}
	var kind, label string
	err := tx.QueryRow(ctx, `SELECT 'run',provider_name FROM aiosources.runs WHERE (status IN ('queued','running','paused') OR `+runs.RetryableScheduledFailureSQL("runs")+`) AND (
$1 IN (config#>>'{auth,secret_ref}',config#>>'{auth,username_ref}',config#>>'{auth,password_ref}')
OR EXISTS (SELECT 1 FROM jsonb_each_text(CASE WHEN jsonb_typeof(config#>'{http,secret_headers}')='object'
THEN config#>'{http,secret_headers}' ELSE '{}'::jsonb END) AS headers WHERE headers.value=$1))
UNION ALL SELECT 'setting',field.key FROM aiosources.settings CROSS JOIN LATERAL jsonb_each_text(value::jsonb) field
WHERE settings.key='aiosources.config.v2' AND field.key=ANY($2) AND field.value=$1
UNION ALL SELECT 'announce',t.key FROM aiosources.settings CROSS JOIN LATERAL jsonb_each(COALESCE(value::jsonb->'trackers','{}'::jsonb)) t
WHERE settings.key='aiosources.config.v2' AND $1 IN (t.value->>'announce_secret',t.value->>'passkey_secret')
UNION ALL SELECT 'proxy',p->>'name' FROM aiosources.network_settings n CROSS JOIN LATERAL jsonb_array_elements(n.proxies) p
WHERE $1 IN (p->>'username_ref',p->>'password_ref',p->>'api_password_ref')
UNION ALL SELECT 'antivirus','' FROM aiosources.virustotal_settings WHERE api_key_secret=$1
UNION ALL SELECT 'channel',nc.name FROM aiosources.notification_channels nc WHERE $1 IN (nc.secret_ref,nc.header_secret_ref)
LIMIT 1`, name, slices.Collect(maps.Keys(settings))).Scan(&kind, &label)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", postgres.Wrap("check encrypted secret dependencies", err)
	}
	switch kind {
	case "run":
		return "an import of “" + label + "” that is active or can resume", nil
	case "setting":
		return settings[label], nil
	case "announce":
		return "the announce URL of source “" + label + "” in Debrid", nil
	case "proxy":
		return "the proxy “" + label + "” in Network → Outgoing", nil
	case "antivirus":
		return "VirusTotal in Security → Antivirus", nil
	default:
		return "the alert channel “" + label + "” in Connections → Alerts", nil
	}
}

func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	var value string
	err := s.pool.QueryRow(ctx, "SELECT value FROM aiosources.settings WHERE key=$1", key).Scan(&value)
	return value, postgres.Wrap("read application setting", err)
}

func (s *Store) SetSettingOnce(ctx context.Context, key, value string) (string, error) {
	if key == "" {
		return "", model.ErrInvalid
	}
	var established string
	// The harmless conflict update returns the winning value even when another
	// transaction establishes it after this statement's initial snapshot.
	err := s.pool.QueryRow(ctx, `INSERT INTO aiosources.settings(key,value) VALUES($1,$2)
ON CONFLICT(key) DO UPDATE SET value=aiosources.settings.value RETURNING value`, key, value).Scan(&established)
	return established, postgres.Wrap("establish application setting", err)
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	if key == "" {
		return model.ErrInvalid
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO aiosources.settings(key,value) VALUES($1,$2)
ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, key, value)
	if err == nil && key == "aiosources.config.v2" {
		s.aioConfigCache.Invalidate()
	}
	return postgres.Wrap("save application setting", err)
}
