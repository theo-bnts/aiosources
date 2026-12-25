package metadata

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/software"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// SoftwareCursors says how far software sources were read. Empty fields keep the
// saved value.
type SoftwareCursors struct {
	NVDSnapshot           string
	NVDSnapshotSHA256     string
	NVDSnapshotAt         *time.Time
	NVDChangesThrough     *time.Time
	WinGetETag            string
	WinGetSyncedAt        *time.Time
	HomebrewETag          string
	HomebrewSyncedAt      *time.Time
	WinGetIconsETag       string
	WinGetIconsSyncedAt   *time.Time
	CaskFlowIconsETag     string
	CaskFlowIconsSyncedAt *time.Time
	FullImport            bool
}

// StoredSoftwareIcon holds the cached source hash and validated icon reference
// for one staged software icon provider entry.
type StoredSoftwareIcon struct {
	SourceHash string
	IconRef    string
}

func (s *Software) SoftwareStatus(ctx context.Context) (model.SoftwareStatus, error) {
	var v model.SoftwareStatus
	err := s.pool.QueryRow(ctx, `SELECT complete,works,nvd_entries,winget_entries,homebrew_entries,
 icons,icons_indexed,winget_icons_indexed,caskflow_icons_indexed,
 imported,position,filtered,skipped,phase,selection,generation,merge_generation,project_after,
 nvd_snapshot,nvd_snapshot_sha256,nvd_snapshot_at,nvd_changes_through,
 winget_etag,winget_synced_at,homebrew_etag,homebrew_synced_at,
 icons_etag,icons_synced_at,winget_icons_etag,winget_icons_synced_at,caskflow_icons_etag,caskflow_icons_synced_at,
 last_import,last_sync,needs_full_import,recovery_reason,retry_at,provider_retry_at,error
 FROM aiosources.sw_sync_state WHERE singleton`).Scan(
		&v.Complete, &v.Works, &v.NVDEntries, &v.WinGetEntries, &v.HomebrewEntries,
		&v.Icons, &v.IconsIndexed, &v.WinGetIconsIndexed, &v.CaskFlowIconsIndexed,
		&v.Imported, &v.Position, &v.Filtered, &v.Skipped, &v.Phase, &v.Selection, &v.Generation, &v.MergeGeneration, &v.ProjectAfter,
		&v.NVDSnapshot, &v.NVDSnapshotSHA256, &v.NVDSnapshotAt, &v.NVDChangesThrough,
		&v.WinGetETag, &v.WinGetSyncedAt, &v.HomebrewETag, &v.HomebrewSyncedAt,
		&v.IconsETag, &v.IconsSyncedAt, &v.WinGetIconsETag, &v.WinGetIconsSyncedAt, &v.CaskFlowIconsETag, &v.CaskFlowIconsSyncedAt,
		&v.LastImport, &v.LastSync, &v.NeedsFullImport, &v.RecoveryReason, &v.RetryAt, &v.ProviderRetryAt, &v.Error,
	)
	return v, postgres.Wrap("read software information status", err)
}

func (s *Software) NextSoftwareUpdate(ctx context.Context, minutes int) (time.Time, error) {
	if minutes < 15 || minutes > 1440 {
		return time.Time{}, model.ErrInvalid
	}
	var next time.Time
	err := s.pool.QueryRow(ctx, `SELECT GREATEST(retry_at,provider_retry_at,
 CASE WHEN NOT complete OR needs_full_import OR merge_generation>0 OR sync_failures>0 THEN now()
      ELSE COALESCE(GREATEST(last_sync,checked_at)+make_interval(mins=>$1),now())
 END) FROM aiosources.sw_sync_state WHERE singleton`, minutes).Scan(&next)
	return next, postgres.Wrap("read software update schedule", err)
}

func (s *Software) SoftwareDue(ctx context.Context, minutes int) (bool, error) {
	next, err := s.NextSoftwareUpdate(ctx, minutes)
	if err != nil {
		return false, err
	}
	return !next.After(time.Now()), nil
}

func PrepareSoftwareImportTx(ctx context.Context, tx pgx.Tx, c model.AIOConfig, nvdReenabled bool) error {
	key := software.SelectionFromConfig(c).Key()
	_, err := tx.Exec(ctx, `UPDATE aiosources.sw_sync_state SET selection=$1,
	 complete=FALSE,merge_generation=0,project_after='',nvd_changes_through=CASE WHEN $2::boolean THEN NULL ELSE nvd_changes_through END,
 `+catalogSettledSQL+` WHERE singleton`, key, nvdReenabled)
	return postgres.Wrap("prepare software catalog filters", err)
}

func (s *Software) TouchSoftwareCheck(ctx context.Context) error {
	_, err := s.worker.Exec(ctx, `UPDATE aiosources.sw_sync_state SET phase='idle',recovery_reason='',checked_at=now(),`+catalogSettledSQL+` WHERE singleton`)
	return postgres.Wrap("record software check time", err)
}

func (s *Software) BeginSoftwareSync(ctx context.Context, sel software.ImportSelection, recoveryReason string) (generation int64, attempt int, err error) {
	phase := "nvd_meta"
	if recoveryReason != "" {
		phase = "recovery"
	}
	err = s.worker.QueryRow(ctx, `UPDATE aiosources.sw_sync_state SET
 generation=generation+1,phase=$1,
 complete=complete AND (selection='' OR selection=$2),
 merge_generation=CASE WHEN selection='' OR selection=$2 THEN merge_generation ELSE 0 END,
 project_after=CASE WHEN selection='' OR selection=$2 THEN project_after ELSE '' END,
 selection=$2,
 recovery_reason=$3,error='',checked_at=now(),`+catalogAttemptSQL+`
 WHERE singleton RETURNING generation,sync_failures`, phase, sel.Key(), recoveryReason).Scan(&generation, &attempt)
	return generation, attempt, postgres.Wrap("begin software catalog sync", err)
}

// BeginSoftwareStaging marks staged rows as ahead of the published catalog until
// the next merge, even when this update fails first.
func (s *Software) BeginSoftwareStaging(ctx context.Context) error {
	_, err := s.worker.Exec(ctx, `UPDATE aiosources.sw_sync_state SET imported=0,position=0,skipped=0,needs_full_import=TRUE,merge_generation=0,project_after='' WHERE singleton`)
	return postgres.Wrap("begin software staging", err)
}

// RestartSoftwareSource forgets how far a source was read before its rows are
// replaced: a partly written source is always read again from the start.
func (s *Software) RestartSoftwareSource(ctx context.Context, source string) error {
	_, err := s.worker.Exec(ctx, `UPDATE aiosources.sw_sync_state SET
 nvd_snapshot_sha256=CASE WHEN $1='nvd' THEN '' ELSE nvd_snapshot_sha256 END,
 nvd_changes_through=CASE WHEN $1='nvd' THEN NULL ELSE nvd_changes_through END,
 winget_etag=CASE WHEN $1='winget' THEN '' ELSE winget_etag END,
 homebrew_etag=CASE WHEN $1='homebrew' THEN '' ELSE homebrew_etag END
 WHERE singleton`, source)
	return postgres.Wrap("restart software source", err)
}

// SaveSoftwareCursors records how far one source was read once all its rows are
// staged. After a failure, the next update only downloads the other sources.
func (s *Software) SaveSoftwareCursors(ctx context.Context, c SoftwareCursors) error {
	_, err := s.worker.Exec(ctx, `UPDATE aiosources.sw_sync_state SET
 nvd_snapshot=CASE WHEN $1<>'' THEN $1 ELSE nvd_snapshot END,
 nvd_snapshot_sha256=CASE WHEN $2<>'' THEN $2 ELSE nvd_snapshot_sha256 END,
 nvd_snapshot_at=COALESCE($3,nvd_snapshot_at),
 nvd_changes_through=COALESCE($4,nvd_changes_through),
 winget_etag=CASE WHEN $6::timestamptz IS NOT NULL THEN $5 ELSE winget_etag END,
 winget_synced_at=COALESCE($6,winget_synced_at),
 homebrew_etag=CASE WHEN $8::timestamptz IS NOT NULL THEN $7 ELSE homebrew_etag END,
 homebrew_synced_at=COALESCE($8,homebrew_synced_at),
 winget_icons_etag=CASE WHEN $10::timestamptz IS NOT NULL THEN $9 ELSE winget_icons_etag END,
 winget_icons_synced_at=COALESCE($10,winget_icons_synced_at),
 caskflow_icons_etag=CASE WHEN $12::timestamptz IS NOT NULL THEN $11 ELSE caskflow_icons_etag END,
 caskflow_icons_synced_at=COALESCE($12,caskflow_icons_synced_at),
 icons_synced_at=GREATEST(COALESCE($10,winget_icons_synced_at),COALESCE($12,caskflow_icons_synced_at)),
 last_import=CASE WHEN $13::boolean THEN now() ELSE last_import END
 WHERE singleton`,
		c.NVDSnapshot, c.NVDSnapshotSHA256, c.NVDSnapshotAt, c.NVDChangesThrough,
		c.WinGetETag, c.WinGetSyncedAt, c.HomebrewETag, c.HomebrewSyncedAt,
		c.WinGetIconsETag, c.WinGetIconsSyncedAt, c.CaskFlowIconsETag, c.CaskFlowIconsSyncedAt, c.FullImport)
	return postgres.Wrap("save software source progress", err)
}

func (s *Software) SetSoftwarePhase(ctx context.Context, phase string) error {
	_, err := s.worker.Exec(ctx, `UPDATE aiosources.sw_sync_state SET phase=$1 WHERE singleton`, phase)
	return postgres.Wrap("update software sync phase", err)
}

// SaveSoftwareSourceBatch upserts normalized entries from NVD, WinGet or
// Homebrew Cask into sw_source_entries. When incremental is true (or within the
// same generation), array fields merge with prior entries instead of overwriting.
func (s *Software) SaveSoftwareSourceBatch(ctx context.Context, generation int64, entries []software.SourceEntry, readCount, skippedCount int64, incremental bool) error {
	tx, err := s.worker.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin software source batch", err)
	}
	defer postgres.Rollback(tx)

	if len(entries) > 0 {
		var nvdIDs []string
		for _, entry := range entries {
			if entry.Source == "nvd" {
				nvdIDs = append(nvdIDs, entry.ExternalID)
			}
		}
		latestVersions := make(map[string]string)
		if len(nvdIDs) > 0 {
			rows, err := tx.Query(ctx, `SELECT external_id,latest_version FROM aiosources.sw_source_entries
 WHERE source='nvd' AND external_id=ANY($1::text[]) AND (sw_seen=$2 OR $3::boolean)`, nvdIDs, generation, incremental)
			if err != nil {
				return postgres.Wrap("read staged CPE versions", err)
			}
			for rows.Next() {
				var id, version string
				if err = rows.Scan(&id, &version); err != nil {
					rows.Close()
					return postgres.Wrap("read staged CPE version", err)
				}
				latestVersions[id] = version
			}
			if err = rows.Err(); err != nil {
				return postgres.Wrap("read staged CPE versions", err)
			}
		}
		batch := &pgx.Batch{}
		for _, e := range entries {
			if e.Source == "nvd" {
				if previous := latestVersions[e.ExternalID]; software.CompareVersions(previous, e.LatestVersion) > 0 {
					e.LatestVersion = previous
				}
				latestVersions[e.ExternalID] = e.LatestVersion
			}
			part := e.Part
			if part != "o" {
				part = "a"
			}
			platforms := nonNilStrings(e.Platforms)
			tags := nonNilStrings(e.Tags)
			languages := nonNilStrings(e.Languages)
			aliases := nonNilStrings(e.Aliases)
			batch.Queue(`INSERT INTO aiosources.sw_source_entries(
 source,external_id,part,name,vendor,vendor_norm,product_norm,description,license,latest_version,homepage_key,
 platforms,tags,languages,aliases,is_plugin,last_modified_at,sw_seen
) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
ON CONFLICT(source,external_id) DO UPDATE SET
 part=CASE WHEN EXCLUDED.part='a' THEN 'a' ELSE aiosources.sw_source_entries.part END,
 name=CASE WHEN EXCLUDED.name<>'' THEN EXCLUDED.name ELSE aiosources.sw_source_entries.name END,
 vendor=CASE WHEN EXCLUDED.vendor<>'' THEN EXCLUDED.vendor ELSE aiosources.sw_source_entries.vendor END,
 vendor_norm=CASE WHEN EXCLUDED.vendor_norm<>'' THEN EXCLUDED.vendor_norm ELSE aiosources.sw_source_entries.vendor_norm END,
 product_norm=CASE WHEN EXCLUDED.product_norm<>'' THEN EXCLUDED.product_norm ELSE aiosources.sw_source_entries.product_norm END,
 description=CASE WHEN EXCLUDED.description='' AND ($19::boolean OR aiosources.sw_source_entries.sw_seen=EXCLUDED.sw_seen) THEN aiosources.sw_source_entries.description ELSE EXCLUDED.description END,
 license=CASE WHEN EXCLUDED.license='' AND ($19::boolean OR aiosources.sw_source_entries.sw_seen=EXCLUDED.sw_seen) THEN aiosources.sw_source_entries.license ELSE EXCLUDED.license END,
 latest_version=EXCLUDED.latest_version,
 homepage_key=CASE WHEN EXCLUDED.homepage_key='' AND ($19::boolean OR aiosources.sw_source_entries.sw_seen=EXCLUDED.sw_seen) THEN aiosources.sw_source_entries.homepage_key ELSE EXCLUDED.homepage_key END,
 platforms=CASE WHEN $19::boolean OR aiosources.sw_source_entries.sw_seen=EXCLUDED.sw_seen
  THEN ARRAY(SELECT DISTINCT x FROM unnest(aiosources.sw_source_entries.platforms || EXCLUDED.platforms) AS x ORDER BY x)
  ELSE EXCLUDED.platforms END,
 tags=CASE WHEN $19::boolean OR aiosources.sw_source_entries.sw_seen=EXCLUDED.sw_seen
  THEN ARRAY(SELECT DISTINCT x FROM unnest(aiosources.sw_source_entries.tags || EXCLUDED.tags) AS x ORDER BY x)
  ELSE EXCLUDED.tags END,
 languages=CASE WHEN $19::boolean OR aiosources.sw_source_entries.sw_seen=EXCLUDED.sw_seen
  THEN ARRAY(SELECT DISTINCT x FROM unnest(aiosources.sw_source_entries.languages || EXCLUDED.languages) AS x ORDER BY x)
  ELSE EXCLUDED.languages END,
 aliases=CASE WHEN $19::boolean OR aiosources.sw_source_entries.sw_seen=EXCLUDED.sw_seen
  THEN ARRAY(SELECT DISTINCT x FROM unnest(aiosources.sw_source_entries.aliases || EXCLUDED.aliases) AS x ORDER BY x)
  ELSE EXCLUDED.aliases END,
 is_plugin=CASE WHEN $19::boolean OR aiosources.sw_source_entries.sw_seen=EXCLUDED.sw_seen
  THEN (aiosources.sw_source_entries.is_plugin AND EXCLUDED.is_plugin)
  ELSE EXCLUDED.is_plugin END,
 last_modified_at=COALESCE(GREATEST(aiosources.sw_source_entries.last_modified_at,EXCLUDED.last_modified_at),EXCLUDED.last_modified_at,aiosources.sw_source_entries.last_modified_at),
 sw_seen=EXCLUDED.sw_seen`,
				e.Source, e.ExternalID, part, e.Name, e.Vendor, e.VendorNorm, e.ProductNorm, e.Description, e.License, e.LatestVersion, e.HomepageKey,
				platforms, tags, languages, aliases, e.IsPlugin, e.LastModifiedAt, generation, incremental)
		}
		if err = postgres.ExecBatch(ctx, tx, batch, "save software source batch"); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE aiosources.sw_sync_state SET position=position+$1,imported=imported+$2,skipped=skipped+$3 WHERE singleton`,
		readCount, int64(len(entries)), skippedCount); err != nil {
		return postgres.Wrap("advance software sync progress", err)
	}
	return postgres.Wrap("commit software source batch", tx.Commit(ctx))
}

// PruneSoftwareSourceEntries deletes stale rows for one fully refreshed source
// without touching untouched sources or live searchable aio_works.
func (s *Software) PruneSoftwareSourceEntries(ctx context.Context, source string, generation int64) error {
	_, err := s.worker.Exec(ctx, `DELETE FROM aiosources.sw_source_entries WHERE source=$1 AND sw_seen<$2`, source, generation)
	return postgres.Wrap("prune software source entries", err)
}

const updateSoftwareIconCountsSQL = `UPDATE aiosources.sw_sync_state SET
 winget_icons_indexed=(SELECT count(*) FROM aiosources.sw_icons WHERE provider='winget' AND icon_ref<>''),
 caskflow_icons_indexed=(SELECT count(*) FROM aiosources.sw_icons WHERE provider='caskflow' AND icon_ref<>''),
 icons_indexed=(SELECT count(*) FROM aiosources.sw_icons WHERE icon_ref<>''),
 skipped=skipped+$1
 WHERE singleton`

// SaveSoftwareProviderIcons atomically replaces one provider's remote icon
// metadata index (zero remote image bytes are ever downloaded or stored).
func (s *Software) SaveSoftwareProviderIcons(ctx context.Context, provider string, generation int64, icons []software.IconEntry, skipped int64) error {
	tx, err := s.worker.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin software icons save", err)
	}
	defer postgres.Rollback(tx)

	if len(icons) > 0 {
		batch := &pgx.Batch{}
		for _, ic := range icons {
			batch.Queue(`INSERT INTO aiosources.sw_icons(provider,external_id,icon_ref,source_hash,sw_seen) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(provider,external_id) DO UPDATE SET icon_ref=EXCLUDED.icon_ref,source_hash=EXCLUDED.source_hash,sw_seen=EXCLUDED.sw_seen`,
				provider, strings.ToLower(strings.TrimSpace(ic.ExternalID)), ic.IconRef, ic.SourceHash, generation)
		}
		if err = postgres.ExecBatch(ctx, tx, batch, "save software icons"); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `DELETE FROM aiosources.sw_icons WHERE provider=$1 AND sw_seen<$2`, provider, generation); err != nil {
		return postgres.Wrap("prune stale software icons", err)
	}
	if _, err = tx.Exec(ctx, updateSoftwareIconCountsSQL, skipped); err != nil {
		return postgres.Wrap("update software icons count", err)
	}
	return postgres.Wrap("commit software icons", tx.Commit(ctx))
}

// LoadSoftwareIconHashes reads previously scanned source hashes and validated
// icon references for one provider so incremental syncs skip unchanged entries.
func (s *Software) LoadSoftwareIconHashes(ctx context.Context, provider string) (map[string]StoredSoftwareIcon, error) {
	rows, err := s.worker.Query(ctx, `SELECT external_id,source_hash,icon_ref FROM aiosources.sw_icons WHERE provider=$1`, provider)
	if err != nil {
		return nil, postgres.Wrap("load software icon hashes", err)
	}
	defer rows.Close()
	out := make(map[string]StoredSoftwareIcon)
	for rows.Next() {
		var id, hash, ref string
		if err = rows.Scan(&id, &hash, &ref); err != nil {
			return nil, postgres.Wrap("scan software icon hash", err)
		}
		out[id] = StoredSoftwareIcon{SourceHash: hash, IconRef: ref}
	}
	return out, postgres.Wrap("read software icon hashes", rows.Err())
}

// TouchSoftwareIcons marks unchanged provider icon rows as seen in the current
// generation so subsequent pruning retains them.
func (s *Software) TouchSoftwareIcons(ctx context.Context, provider string, generation int64, externalIDs []string) error {
	const chunkSize = 2000
	for start := 0; start < len(externalIDs); start += chunkSize {
		chunk := externalIDs[start:min(start+chunkSize, len(externalIDs))]
		if _, err := s.worker.Exec(ctx, `UPDATE aiosources.sw_icons SET sw_seen=$1 WHERE provider=$2 AND external_id=ANY($3::text[])`,
			generation, provider, chunk); err != nil {
			return postgres.Wrap("touch software icons", err)
		}
	}
	return nil
}

// SaveSoftwareIconBatch persists one resumable batch of scanned icon entries.
// When a newly scanned manifest version lacks an icon (empty IconRef), any
// previously resolved IconRef for that package is preserved.
func (s *Software) SaveSoftwareIconBatch(ctx context.Context, generation int64, icons []software.IconEntry, readCount, skipped int64) error {
	tx, err := s.worker.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin software icon batch", err)
	}
	defer postgres.Rollback(tx)

	if len(icons) > 0 {
		batch := &pgx.Batch{}
		for _, ic := range icons {
			batch.Queue(`INSERT INTO aiosources.sw_icons(provider,external_id,icon_ref,source_hash,sw_seen) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(provider,external_id) DO UPDATE SET
  icon_ref=COALESCE(NULLIF(EXCLUDED.icon_ref,''),aiosources.sw_icons.icon_ref),
  source_hash=EXCLUDED.source_hash,
  sw_seen=EXCLUDED.sw_seen`,
				ic.Provider, strings.ToLower(strings.TrimSpace(ic.ExternalID)), ic.IconRef, ic.SourceHash, generation)
		}
		if err = postgres.ExecBatch(ctx, tx, batch, "save software icon batch"); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE aiosources.sw_sync_state SET
 winget_icons_indexed=(SELECT count(*) FROM aiosources.sw_icons WHERE provider='winget' AND icon_ref<>''),
 caskflow_icons_indexed=(SELECT count(*) FROM aiosources.sw_icons WHERE provider='caskflow' AND icon_ref<>''),
 icons_indexed=(SELECT count(*) FROM aiosources.sw_icons WHERE icon_ref<>''),
 position=position+$1,
 skipped=skipped+$2
 WHERE singleton`, readCount, skipped); err != nil {
		return postgres.Wrap("advance software icon progress", err)
	}
	return postgres.Wrap("commit software icon batch", tx.Commit(ctx))
}

// PruneSoftwareProviderIcons deletes rows for packages removed from a provider
// index and returns how many pruned rows had a resolved icon reference.
func (s *Software) PruneSoftwareProviderIcons(ctx context.Context, provider string, generation int64) (int64, error) {
	tx, err := s.worker.Begin(ctx)
	if err != nil {
		return 0, postgres.Wrap("begin prune software icons", err)
	}
	defer postgres.Rollback(tx)
	var prunedWithIcon int64
	if err = tx.QueryRow(ctx, `WITH removed AS (
 DELETE FROM aiosources.sw_icons WHERE provider=$1 AND sw_seen<$2 RETURNING icon_ref
) SELECT count(*) FROM removed WHERE icon_ref<>''`, provider, generation).Scan(&prunedWithIcon); err != nil {
		return 0, postgres.Wrap("prune software icons", err)
	}
	if _, err = tx.Exec(ctx, updateSoftwareIconCountsSQL, int64(0)); err != nil {
		return 0, postgres.Wrap("refresh software icon counts", err)
	}
	return prunedWithIcon, postgres.Wrap("commit prune software icons", tx.Commit(ctx))
}

// ClearSoftwareIcons drops all staged remote icon metadata when disabled.
func (s *Software) ClearSoftwareIcons(ctx context.Context) error {
	tx, err := s.worker.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin clear software icons", err)
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, `TRUNCATE aiosources.sw_icons`); err != nil {
		return postgres.Wrap("clear software icons", err)
	}
	if _, err = tx.Exec(ctx, `UPDATE aiosources.sw_sync_state SET
 icons_indexed=0,winget_icons_indexed=0,caskflow_icons_indexed=0,
 icons_etag='',icons_synced_at=NULL,
 winget_icons_etag='',winget_icons_synced_at=NULL,
 caskflow_icons_etag='',caskflow_icons_synced_at=NULL
 WHERE singleton`); err != nil {
		return postgres.Wrap("reset software icon state", err)
	}
	return postgres.Wrap("commit clear software icons", tx.Commit(ctx))
}

// LoadSoftwareStaging reads staged source entries and optional WinGet/CaskFlow
// icon references for deterministic merging and projection.
func (s *Software) LoadSoftwareStaging(ctx context.Context, includeNVD, includeIcons bool) ([]software.SourceEntry, []software.IconEntry, error) {
	query := `SELECT source,external_id,part,name,vendor,vendor_norm,product_norm,description,license,latest_version,homepage_key,platforms,tags,languages,aliases,is_plugin,last_modified_at
 FROM aiosources.sw_source_entries`
	if !includeNVD {
		query += ` WHERE source<>'nvd'`
	}
	rows, err := s.worker.Query(ctx, query)
	if err != nil {
		return nil, nil, postgres.Wrap("load software staging entries", err)
	}
	entries := []software.SourceEntry{}
	for rows.Next() {
		var e software.SourceEntry
		if err = rows.Scan(
			&e.Source, &e.ExternalID, &e.Part, &e.Name, &e.Vendor, &e.VendorNorm, &e.ProductNorm,
			&e.Description, &e.License, &e.LatestVersion, &e.HomepageKey,
			&e.Platforms, &e.Tags, &e.Languages, &e.Aliases, &e.IsPlugin, &e.LastModifiedAt,
		); err != nil {
			rows.Close()
			return nil, nil, postgres.Wrap("scan software staging entry", err)
		}
		entries = append(entries, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, nil, postgres.Wrap("read software staging entries", err)
	}

	var icons []software.IconEntry
	if includeIcons {
		iconRows, err := s.worker.Query(ctx, `SELECT provider,external_id,icon_ref,source_hash FROM aiosources.sw_icons WHERE icon_ref<>'' ORDER BY provider,external_id`)
		if err != nil {
			return nil, nil, postgres.Wrap("load software icons", err)
		}
		for iconRows.Next() {
			var ic software.IconEntry
			if err = iconRows.Scan(&ic.Provider, &ic.ExternalID, &ic.IconRef, &ic.SourceHash); err != nil {
				iconRows.Close()
				return nil, nil, postgres.Wrap("scan software icon", err)
			}
			icons = append(icons, ic)
		}
		err = iconRows.Err()
		iconRows.Close()
		if err != nil {
			return nil, nil, postgres.Wrap("read software icons", err)
		}
	}
	return entries, icons, nil
}

// StageMergedSoftwareCatalog writes merged Software entries into sw_catalog,
// sw_aliases and sw_external_ids in bounded chunks without locking shared
// metadata, then records merge_generation so projection can resume safely.
func (s *Software) StageMergedSoftwareCatalog(ctx context.Context, generation int64, items []software.MergedSoftware, stats software.MergeStats) error {
	const chunkSize = 500
	for start := 0; start < len(items); start += chunkSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk := items[start:min(start+chunkSize, len(items))]
		if err := s.stageMergedSoftwareChunk(ctx, generation, chunk); err != nil {
			return err
		}
	}
	tag, err := s.worker.Exec(ctx, `UPDATE aiosources.sw_sync_state SET
 merge_generation=$1,project_after='',filtered=$2,skipped=skipped+$3
 WHERE singleton AND generation=$1`, generation, stats.Filtered, stats.Skipped)
	if err != nil {
		return postgres.Wrap("save software merge checkpoint", err)
	}
	if tag.RowsAffected() != 1 {
		return model.ErrConflict
	}
	return nil
}

func (s *Software) stageMergedSoftwareChunk(ctx context.Context, generation int64, chunk []software.MergedSoftware) error {
	tx, err := s.worker.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin software merge chunk", err)
	}
	defer postgres.Rollback(tx)

	keys := make([]string, len(chunk))
	for i, item := range chunk {
		keys[i] = item.SoftwareKey
	}

	catBatch := &pgx.Batch{}
	for _, item := range chunk {
		catBatch.Queue(`INSERT INTO aiosources.sw_catalog(
 software_key,name,normalized,vendor,vendor_norm,part,description,license,latest_version,
 platforms,tags,languages,nvd_cpe,winget_id,homebrew_cask,icon_ref,sw_generation
) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
ON CONFLICT(software_key) DO UPDATE SET
 name=EXCLUDED.name,normalized=EXCLUDED.normalized,vendor=EXCLUDED.vendor,vendor_norm=EXCLUDED.vendor_norm,
 part=EXCLUDED.part,description=EXCLUDED.description,license=EXCLUDED.license,latest_version=EXCLUDED.latest_version,
 platforms=EXCLUDED.platforms,tags=EXCLUDED.tags,languages=EXCLUDED.languages,
 nvd_cpe=EXCLUDED.nvd_cpe,winget_id=EXCLUDED.winget_id,homebrew_cask=EXCLUDED.homebrew_cask,
 icon_ref=EXCLUDED.icon_ref,sw_generation=EXCLUDED.sw_generation`,
			item.SoftwareKey, item.Name, item.Normalized, item.Info.Vendor, software.VendorNorm(item.Info.Vendor),
			item.Part, item.Info.Description, item.Info.License, item.Info.LatestVersion,
			nonNilStrings(item.Info.Platforms), nonNilStrings(item.Info.Tags), nonNilStrings(item.Info.Languages),
			item.Info.NVDCPE, item.Info.WinGetID, item.Info.HomebrewCask, item.Info.IconRef, generation)
	}
	if err = postgres.ExecBatch(ctx, tx, catBatch, "upsert sw_catalog"); err != nil {
		return err
	}

	if _, err = tx.Exec(ctx, `DELETE FROM aiosources.sw_aliases WHERE software_key=ANY($1::text[])`, keys); err != nil {
		return postgres.Wrap("clear sw_aliases", err)
	}
	if _, err = tx.Exec(ctx, `DELETE FROM aiosources.sw_external_ids WHERE software_key=ANY($1::text[])`, keys); err != nil {
		return postgres.Wrap("clear sw_external_ids", err)
	}
	subBatch := &pgx.Batch{}
	for _, item := range chunk {
		for _, alias := range item.Aliases {
			norm := model.NormalizeTitle(alias)
			if norm == "" {
				continue
			}
			subBatch.Queue(`INSERT INTO aiosources.sw_aliases(software_key,alias,normalized) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`,
				item.SoftwareKey, alias, norm)
		}
		for _, ext := range item.ExternalIDs {
			subBatch.Queue(`INSERT INTO aiosources.sw_external_ids(kind,external_id,external_lower,software_key) VALUES($1,$2,$3,$4)
 ON CONFLICT(kind,external_lower) DO UPDATE SET external_id=EXCLUDED.external_id,software_key=EXCLUDED.software_key`,
				ext.Kind, ext.Value, strings.ToLower(ext.Value), item.SoftwareKey)
		}
	}
	if err = postgres.ExecBatch(ctx, tx, subBatch, "upsert software aliases/external ids"); err != nil {
		return err
	}
	return postgres.Wrap("commit software merge chunk", tx.Commit(ctx))
}

type stagedSoftwareRow struct {
	SoftwareKey string
	Name        string
	Info        model.SoftwareInformation
	Aliases     []string
}

func (s *Software) readSoftwareProjectionChunk(ctx context.Context, generation int64, after string, limit int) ([]stagedSoftwareRow, error) {
	rows, err := s.worker.Query(ctx, `SELECT c.software_key,c.name,c.vendor,c.description,c.license,c.latest_version,
 c.part,c.platforms,c.tags,c.languages,c.nvd_cpe,c.winget_id,c.homebrew_cask,c.icon_ref,
 COALESCE(ARRAY(SELECT a.alias FROM aiosources.sw_aliases a WHERE a.software_key=c.software_key ORDER BY a.alias),'{}'::text[])
 FROM aiosources.sw_catalog c
 WHERE c.software_key>$1 AND c.sw_generation=$2
 ORDER BY c.software_key LIMIT $3`, after, generation, limit)
	if err != nil {
		return nil, postgres.Wrap("scan staged software catalog", err)
	}
	chunk := make([]stagedSoftwareRow, 0, limit)
	for rows.Next() {
		var row stagedSoftwareRow
		if err = rows.Scan(
			&row.SoftwareKey, &row.Name, &row.Info.Vendor, &row.Info.Description, &row.Info.License, &row.Info.LatestVersion,
			&row.Info.Part, &row.Info.Platforms, &row.Info.Tags, &row.Info.Languages,
			&row.Info.NVDCPE, &row.Info.WinGetID, &row.Info.HomebrewCask, &row.Info.IconRef,
			&row.Aliases,
		); err != nil {
			rows.Close()
			return nil, err
		}
		row.Info.HasIcon = row.Info.IconRef != ""
		chunk = append(chunk, row)
	}
	err = rows.Err()
	rows.Close()
	return chunk, err
}

// ProjectSoftwareCatalog materializes staged sw_catalog rows into aio_works and
// aio_titles in bounded 500-item chunks, persisting project_after per chunk so
// an interrupted projection resumes from PostgreSQL without re-merging.
func (s *Software) ProjectSoftwareCatalog(ctx context.Context, generation int64, onProgress func(int64)) error {
	const chunkSize = 500
	var after string
	if err := s.worker.QueryRow(ctx, `SELECT CASE WHEN merge_generation=$1 THEN project_after ELSE '' END FROM aiosources.sw_sync_state WHERE singleton`, generation).Scan(&after); err != nil {
		return postgres.Wrap("read software projection cursor", err)
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk, err := s.readSoftwareProjectionChunk(ctx, generation, after, chunkSize)
		if err != nil {
			return err
		}
		if len(chunk) == 0 {
			return nil
		}
		if err := s.projectSoftwareChunk(ctx, generation, chunk); err != nil {
			return err
		}
		after = chunk[len(chunk)-1].SoftwareKey
		if onProgress != nil {
			onProgress(int64(len(chunk)))
		}
	}
}

func (s *Software) projectSoftwareChunk(ctx context.Context, generation int64, chunk []stagedSoftwareRow) error {
	tx, err := s.worker.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin software projection chunk", err)
	}
	defer postgres.Rollback(tx)

	keys := make([]string, len(chunk))
	for i, item := range chunk {
		keys[i] = item.SoftwareKey
	}

	if _, err = tx.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR UPDATE`); err != nil {
		return postgres.Wrap("lock software metadata state", err)
	}

	// Read previous aio_works for signature diffing so unchanged rows keep their revision.
	prevRows, err := tx.Query(ctx, `SELECT `+WorkColumns+` FROM aiosources.aio_works w WHERE media_type='software' AND software_key<>'' AND software_key=ANY($1::text[])`, keys)
	if err != nil {
		return err
	}
	previous := make(map[string]model.AIOWork, len(chunk))
	for prevRows.Next() {
		w, e := ScanWork(prevRows)
		if e != nil {
			prevRows.Close()
			return e
		}
		previous[w.SoftwareKey] = w
	}
	err = prevRows.Err()
	prevRows.Close()
	if err != nil {
		return err
	}

	works := make([]model.AIOWork, len(chunk))
	changed := []string{}
	changedAliases := []string{}
	for i, item := range chunk {
		w := model.AIOWork{
			Type:             "software",
			SoftwareKey:      item.SoftwareKey,
			DisplayTitle:     item.Name,
			LocalizedTitles:  map[string]string{"en": item.Name},
			LocalizedPosters: map[string]string{},
			PosterPath:       item.Info.IconRef,
			Years:            []int{},
			Titles:           projectedCatalogTitles(item.Name, item.Aliases),
			Software:         item.Info,
		}
		works[i] = w
		old, exists := previous[w.SoftwareKey]
		if !exists || softwareSignature(old) != softwareSignature(w) {
			changed = append(changed, w.SoftwareKey)
			changedAliases = appendNormalizedAliases(changedAliases, old.Titles, w.Titles)
		}
	}

	type workRow struct {
		SoftwareKey     string                    `json:"software_key"`
		DisplayTitle    string                    `json:"display_title"`
		Normalized      string                    `json:"normalized"`
		LocalizedTitles map[string]string         `json:"localized_titles"`
		PosterPath      string                    `json:"poster_path"`
		Software        model.SoftwareInformation `json:"software"`
	}
	payload := make([]workRow, len(works))
	for i, w := range works {
		payload[i] = workRow{
			SoftwareKey:     w.SoftwareKey,
			DisplayTitle:    w.DisplayTitle,
			Normalized:      model.NormalizeTitle(w.DisplayTitle),
			LocalizedTitles: w.LocalizedTitles,
			PosterPath:      w.PosterPath,
			Software:        w.Software,
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	retRows, err := tx.Query(ctx, `INSERT INTO aiosources.aio_works(media_type,software_key,display_title,software_normalized,localized_titles,localized_posters,poster_path,years,software_data,sw_generation)
 SELECT 'software',software_key,display_title,normalized,localized_titles,'{}'::jsonb,COALESCE(poster_path,''),'{}'::int[],COALESCE(software,'{}'::jsonb),$2
 FROM jsonb_to_recordset($1::jsonb) AS i(software_key text,display_title text,normalized text,localized_titles jsonb,poster_path text,software jsonb) ORDER BY software_key
 ON CONFLICT(software_key) WHERE software_key<>'' DO UPDATE SET
  display_title=EXCLUDED.display_title,software_normalized=EXCLUDED.software_normalized,localized_titles=EXCLUDED.localized_titles,
  poster_path=EXCLUDED.poster_path,software_data=EXCLUDED.software_data,sw_generation=EXCLUDED.sw_generation,
  revision=aiosources.aio_works.revision+CASE WHEN EXCLUDED.software_key=ANY($3::text[]) THEN 1 ELSE 0 END,updated_at=now()
 RETURNING id,software_key`, body, generation, changed)
	if err != nil {
		return postgres.Wrap("publish software works", err)
	}
	byKey := make(map[string]int64, len(works))
	for retRows.Next() {
		var id int64
		var key string
		if err = retRows.Scan(&id, &key); err != nil {
			retRows.Close()
			return err
		}
		byKey[key] = id
	}
	err = retRows.Err()
	retRows.Close()
	if err != nil {
		return err
	}

	if len(changed) > 0 {
		changedIDs := make([]int64, 0, len(changed))
		changedSet := make(map[string]struct{}, len(changed))
		for _, k := range changed {
			changedSet[k] = struct{}{}
			changedIDs = append(changedIDs, byKey[k])
		}
		titleRows := []catalogTitleRow{}
		for _, w := range works {
			if _, ok := changedSet[w.SoftwareKey]; !ok {
				continue
			}
			wid := byKey[w.SoftwareKey]
			for _, t := range w.Titles {
				titleRows = append(titleRows, catalogTitleRow{WorkID: wid, Title: t, Normalized: model.NormalizeTitle(t)})
			}
		}
		if err = replaceChangedCatalogTitles(ctx, tx, softwareProjectionTarget, changedIDs, changed, changedAliases, titleRows); err != nil {
			return err
		}
	}
	lastKey := chunk[len(chunk)-1].SoftwareKey
	if _, err = tx.Exec(ctx, `UPDATE aiosources.sw_sync_state SET project_after=$1 WHERE singleton AND merge_generation=$2`, lastKey, generation); err != nil {
		return postgres.Wrap("advance software projection cursor", err)
	}
	return postgres.Wrap("commit software projection chunk", tx.Commit(ctx))
}

func softwareSignature(w model.AIOWork) string {
	return catalogWorkSignature(w, w.DisplayTitle, model.SoftwareInformation{
		Vendor: w.Software.Vendor, Platforms: w.Software.Platforms,
		NVDCPE: w.Software.NVDCPE, WinGetID: w.Software.WinGetID, HomebrewCask: w.Software.HomebrewCask,
	})
}

// FinishSoftwareSync swaps/prunes stale software works and catalog rows after
// projection finishes, queues existing software torrents once, and publishes
// fresh counters without holding aio_state FOR UPDATE across full scans or counts.
// A package can join another registry entry and change its key. Only the keys
// used by a manual choice or an alert matter.
const movedSoftwareKeysSQL = `SELECT DISTINCT ON (c.software_key) c.software_key AS old_key,e.software_key
 FROM aiosources.sw_catalog c JOIN aiosources.sw_external_ids e
  ON (e.kind,e.external_lower) IN (('winget_id',lower(c.winget_id)),('homebrew_cask',lower(c.homebrew_cask)),('nvd_cpe',lower(c.nvd_cpe)))
 WHERE c.sw_generation<>$1 AND e.software_key<>c.software_key AND c.software_key IN (
  SELECT software_key FROM aiosources.aio_match_reviews WHERE active AND media_type='software'
  UNION SELECT w.software_key FROM aiosources.aio_works w JOIN aiosources.release_alerts a ON a.work_id=w.id WHERE w.media_type='software')
 ORDER BY c.software_key,array_position(ARRAY['winget_id','homebrew_cask','nvd_cpe'],e.kind)`

func (s *Software) FinishSoftwareSync(ctx context.Context, runGeneration, projectionGeneration int64, sel software.ImportSelection) error {
	pool := s.worker
	// The manual choices and the alerts follow a changed key, and removing the old
	// work queues its torrents.
	if _, err := pool.Exec(ctx, `UPDATE aiosources.aio_match_reviews r SET software_key=moved.software_key,revision=r.revision+1,updated_at=now()
 FROM (`+movedSoftwareKeysSQL+`) moved WHERE r.active AND r.media_type='software' AND r.software_key=moved.old_key`, projectionGeneration); err != nil {
		return postgres.Wrap("move manual software choices", err)
	}
	if _, err := pool.Exec(ctx, moveReleaseAlertsSQL(`SELECT old.id AS old_id,kept.id AS new_id FROM (`+movedSoftwareKeysSQL+`) moved
 JOIN aiosources.aio_works old ON old.media_type='software' AND old.software_key<>'' AND old.software_key=moved.old_key
 JOIN aiosources.aio_works kept ON kept.media_type='software' AND kept.software_key<>'' AND kept.software_key=moved.software_key`), projectionGeneration); err != nil {
		return postgres.Wrap("move release alerts", err)
	}
	if err := pruneStaleCatalogWorks(ctx, pool, projectionGeneration, staleSoftwareWorksSpec); err != nil {
		return err
	}

	if _, err := pool.Exec(ctx, `DELETE FROM aiosources.sw_catalog c
 WHERE c.sw_generation<>$1
  AND NOT EXISTS(SELECT 1 FROM aiosources.aio_match_reviews rev WHERE rev.active AND rev.media_type='software' AND rev.software_key=c.software_key)`, projectionGeneration); err != nil {
		return postgres.Wrap("prune stale sw_catalog", err)
	}

	var wasComplete bool
	if err := pool.QueryRow(ctx, `SELECT complete FROM aiosources.sw_sync_state WHERE singleton`).Scan(&wasComplete); err != nil {
		return postgres.Wrap("read software completion state", err)
	}
	_, err := pool.Exec(ctx, `WITH backfill AS (
 INSERT INTO aiosources.settings(key,value) VALUES('software.matching.v1','1') ON CONFLICT DO NOTHING RETURNING 1
)
INSERT INTO aiosources.aio_match_queue(provider_id,source_id)
 SELECT t.provider_id,t.source_id FROM aiosources.torrents t
 WHERE (NOT $1::boolean OR EXISTS(SELECT 1 FROM backfill))
  AND NOT (COALESCE(t.fields->'categories',t.fields->'category','null')::text ~ '\m4050\M')
  AND (
   lower(COALESCE(t.fields->>'media_type',t.fields->>'type','')) IN ('software','app','application','apps','0day','iso','mac','macos','mobile','ios','android','apk')
   OR t.fields ?| ARRAY['software_key','winget_id','winget','homebrew_cask','brew_cask','nvd_cpe','cpe']
   OR COALESCE(t.fields->'categories',t.fields->'category','null')::text ~ '\m(4000|4010|4020|4030|4040|4060|4070)\M'
   OR concat_ws(' ',t.fields->>'category_name',t.fields->>'subcategory_name') ~* '(software|logiciel|application|0day|macos|android|apk)'
   OR t.fields->>'title' ~* '\m(Win64|Win32|macOS|OSX|AppImage|DMG|APK|IPA|VST3?|AAX|Multilingual|Portable)\M'
  )
 ORDER BY t.provider_id,t.source_id
 ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1`, wasComplete)
	if err != nil {
		return postgres.Wrap("queue software torrents for matching", err)
	}

	tag, err := pool.Exec(ctx, `UPDATE aiosources.sw_sync_state SET
 complete=TRUE,
 phase='idle',
 works=(SELECT count(*) FROM aiosources.aio_works WHERE media_type='software' AND software_key<>''),
 nvd_entries=(SELECT count(*) FROM aiosources.sw_source_entries WHERE source='nvd'),
 winget_entries=(SELECT count(*) FROM aiosources.sw_source_entries WHERE source='winget'),
 homebrew_entries=(SELECT count(*) FROM aiosources.sw_source_entries WHERE source='homebrew'),
 icons=(SELECT count(*) FROM aiosources.aio_works WHERE media_type='software' AND software_key<>'' AND poster_path<>''),
 winget_icons_indexed=(SELECT count(*) FROM aiosources.sw_icons WHERE provider='winget' AND icon_ref<>''),
 caskflow_icons_indexed=(SELECT count(*) FROM aiosources.sw_icons WHERE provider='caskflow' AND icon_ref<>''),
 icons_indexed=(SELECT count(*) FROM aiosources.sw_icons WHERE icon_ref<>''),
 icons_etag='',
 last_import=COALESCE(last_import,now()),
 last_sync=now(),
 needs_full_import=FALSE,
 merge_generation=0,
 project_after='',
 recovery_reason='',
 checked_at=now(),`+catalogSettledSQL+`
 WHERE singleton AND selection=$1 AND generation=$2`, sel.Key(), runGeneration)
	if err != nil {
		return postgres.Wrap("complete software catalog sync", err)
	}
	if tag.RowsAffected() != 1 {
		return model.ErrConflict
	}
	return nil
}

func (s *Software) FailSoftwareUpdate(ctx context.Context, message string, retryAt time.Time, requested bool) error {
	_, err := s.worker.Exec(ctx, `UPDATE aiosources.sw_sync_state SET phase='idle',checked_at=now(),`+catalogFailureSQL+` WHERE singleton`, message, retryAt, requested)
	return postgres.Wrap("retain software update retry", err)
}

// SoftwareWarnings lists what an update skipped without failing.
type SoftwareWarnings struct {
	IconsUnavailable bool
	KeyUnrecognized  bool
	// Imported tells that this update read source records, and not an earlier one.
	Imported bool
}

func (s *Software) RecordSoftwareInformationActivity(ctx context.Context, updateErr error, message string, processed int64, warnings SoftwareWarnings) error {
	level, kind := "info", "software.sync_completed"
	if updateErr != nil {
		level, kind = failedInformationActivity("software", updateErr)
	} else {
		message = "Software information is up to date."
		skipped := int64(0)
		if warnings.Imported {
			state, err := s.SoftwareStatus(ctx)
			if err != nil {
				return err
			}
			skipped = state.Skipped
		}
		switch {
		case warnings.KeyUnrecognized:
			level, kind, message = "warn", "software.nvd_key_unrecognized", "NIST NVD did not recognize the configured API key, so its full archive was used. Check the secret."
		case warnings.IconsUnavailable:
			level, kind, message = "warn", "software.icons_unavailable", "Software information updated without one of its icon indexes. Known icons are kept and the index is read again at the next update."
		case skipped > 0:
			level, kind, message = "warn", "software.records_skipped", "Software information updated. Deprecated or unreadable source records were skipped."
		}
	}
	return s.recordInformationActivity(ctx, level, kind, message, "Software information update", "software", "record software information activity", processed)
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
