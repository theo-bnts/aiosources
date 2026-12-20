package store

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// CatalogPageRequest is read-only traversal state; neither fields nor providers
// are caller-selectable. Zero Limit means the initial default or a cursor's size.
type CatalogPageRequest struct {
	Entities   model.CatalogEntities
	Limit      int
	Cursor     string
	Checkpoint string
	Head       bool
}

// catalogTokenVersion identifies the continuation token format and catalog
// item identity domain. Bumping to 2 after switching CatalogItemID to the
// AIOSources v2 domain ensures peers holding pre-cutover v1 checkpoints get a
// clean authoritative full sync rather than duplicate rows or missed deletes.
const catalogTokenVersion = 2

type catalogToken struct {
	Requested   model.CatalogEntities `json:"requested,omitzero"`
	Entities    model.CatalogEntities `json:"entities,omitzero"`
	Phase       string                `json:"phase,omitempty"`
	AuxLow      int64                 `json:"aux_low,omitempty"`
	DetailsLow  int64                 `json:"details_low,omitempty"`
	AuxHigh     int64                 `json:"aux_high,omitempty"`
	CacheBefore time.Time             `json:"cache_before,omitzero"`
	AuxUpper    int64                 `json:"aux_upper,omitempty"`
	AuxAfter    int64                 `json:"aux_after,omitempty"`
	AuxIdentity string                `json:"aux_identity,omitempty"`
	Version     int                   `json:"v"`
	InstanceID  string                `json:"instance"`
	ShareID     string                `json:"share"`
	Revision    int64                 `json:"revision"`
	Kind        string                `json:"kind"`
	Mode        string                `json:"mode,omitempty"`
	Low         int64                 `json:"low,omitempty"`
	High        int64                 `json:"high"`
	Limit       int                   `json:"limit,omitempty"`
	After       int64                 `json:"after,omitempty"`
}

func signCatalogToken(key []byte, value catalogToken) (string, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("scraper.catalog.continuation.v1\x00"))
	_, _ = mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func parseCatalogToken(key []byte, raw string) (catalogToken, error) {
	var value catalogToken
	if len(raw) > 8192 {
		return value, ErrCatalogCursor
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 2 {
		return value, ErrCatalogCursor
	}
	payload, err := base64.RawURLEncoding.Strict().DecodeString(parts[0])
	if err != nil {
		return value, ErrCatalogCursor
	}
	signature, err := base64.RawURLEncoding.Strict().DecodeString(parts[1])
	if err != nil {
		return value, ErrCatalogCursor
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("scraper.catalog.continuation.v1\x00"))
	_, _ = mac.Write(payload)
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return value, ErrCatalogCursor
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil || (value.Version != 1 && value.Version != catalogTokenVersion) || value.Revision < 1 || value.High < 0 || value.Low < 0 || value.Low > value.High || value.AuxLow < 0 || value.AuxHigh < value.AuxLow || value.DetailsLow < 0 || value.DetailsLow > value.AuxHigh || value.AuxAfter < 0 || value.AuxAfter > value.AuxUpper || (value.Phase != "" && value.Phase != "entities" && value.Phase != "availability" && value.Phase != "details") {
		return catalogToken{}, ErrCatalogCursor
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return catalogToken{}, ErrCatalogCursor
	}
	return value, nil
}

func projectCatalogFields(raw []byte, allowed []string) (map[string]any, error) {
	var source map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&source); err != nil {
		return nil, errors.New("could not decode published catalogue fields")
	}
	return projectCatalogFieldsFromMap(source, allowed), nil
}

func projectCatalogFieldsFromMap(source map[string]any, allowed []string) map[string]any {
	result := make(map[string]any, len(allowed))
	for _, name := range allowed {
		if !catalogField(name) {
			continue
		}
		value, found := source[name]
		if !found {
			continue
		}
		if model.CatalogScalar(value) {
			result[name] = value
			continue
		}
		if values, ok := value.([]any); ok {
			safe := true
			for _, member := range values {
				if !model.CatalogScalar(member) {
					safe = false
					break
				}
			}
			if safe {
				result[name] = value
			}
		}
	}
	return result
}

// Scan live candidates in cursor order. Order both branches so PostgreSQL
// can merge the two indexes and stop as soon as LIMIT is satisfied. OFFSET 0
// keeps the checks above the merge and the anti-lookup local to each candidate.
// Reject superseded revisions with one index probe before resolving all copies
// of a frequently updated origin. Only the candidate and newer versions can
// win. A tombstone removes its own copy, never another provider's live copy.
const catalogFullPageSQL = `
SELECT candidate.origin,candidate.fields,candidate.deleted,candidate.sequence,candidate.provider_id,candidate.source_id
FROM (
    (SELECT origin,fields,deleted,sequence,provider_id,source_id FROM aiosources.catalog_journal
     WHERE sequence>$4 AND sequence<=$1 AND NOT deleted AND ($2 OR provider_id=ANY($3::text[]))
     ORDER BY sequence)
    UNION ALL
    (SELECT origin,fields,deleted,sequence,provider_id,source_id FROM aiosources.catalog_baselines
     WHERE sequence>$4 AND sequence<=$1 AND NOT deleted AND ($2 OR provider_id=ANY($3::text[]))
     ORDER BY sequence)
    ORDER BY sequence OFFSET 0
) candidate
WHERE NOT EXISTS (
    SELECT 1 FROM aiosources.catalog_journal newer
    WHERE newer.provider_id=candidate.provider_id AND newer.source_id=candidate.source_id
      AND newer.origin=candidate.origin AND newer.sequence>candidate.sequence AND newer.sequence<=$1
    OFFSET 0
)
AND candidate.sequence = (
    SELECT sequence FROM (
        SELECT DISTINCT ON (provider_id,source_id) deleted,sequence
        FROM (
            SELECT provider_id,source_id,deleted,sequence FROM aiosources.catalog_journal
            WHERE origin=candidate.origin AND sequence BETWEEN candidate.sequence AND $1 AND ($2 OR provider_id=ANY($3::text[]))
            UNION ALL
            SELECT provider_id,source_id,deleted,sequence FROM aiosources.catalog_baselines
            WHERE origin=candidate.origin AND sequence BETWEEN candidate.sequence AND $1 AND ($2 OR provider_id=ANY($3::text[]))
        ) states
        ORDER BY provider_id,source_id,sequence DESC
    ) copies
    WHERE NOT deleted ORDER BY sequence DESC LIMIT 1
)
ORDER BY candidate.sequence
LIMIT $5`

// Latest local copies are resolved at the immutable high-water mark. Picking a
// live authorized copy before a tombstone prevents deleting an origin that is
// still present through another permitted provider. The delta includes each
// touched original identity exactly once, including an old identity on change.
const catalogIncrementalPageSQL = `
WITH touched AS MATERIALIZED (
    SELECT DISTINCT origin FROM aiosources.catalog_journal
    WHERE sequence>$6 AND sequence<=$1 AND ($2 OR provider_id=ANY($3::text[]))
), states AS (
    SELECT provider_id,source_id,origin,fields,deleted,sequence FROM aiosources.catalog_journal
    WHERE sequence<=$1 AND ($2 OR provider_id=ANY($3::text[]))
      AND origin IN (SELECT origin FROM touched)
    UNION ALL
    SELECT provider_id,source_id,origin,fields,deleted,sequence FROM aiosources.catalog_baselines
    WHERE sequence<=$1 AND ($2 OR provider_id=ANY($3::text[]))
      AND origin IN (SELECT origin FROM touched)
), copies AS (
    SELECT DISTINCT ON (provider_id,source_id,origin) provider_id,source_id,origin,fields,deleted,sequence
    FROM states
    ORDER BY provider_id,source_id,origin,sequence DESC
), chosen AS (
    SELECT DISTINCT ON (origin) provider_id,source_id,origin,fields,deleted,sequence
    FROM copies ORDER BY origin,deleted ASC,sequence DESC
)
SELECT origin,fields,deleted,sequence,provider_id,source_id FROM chosen
WHERE sequence > $4
ORDER BY sequence
LIMIT $5`

func (s *Store) CatalogPage(ctx context.Context, shareID, password string, request CatalogPageRequest) (model.CatalogEnvelope, error) {
	download, err := s.BeginCatalogDownload(ctx, shareID, password)
	if err != nil {
		return model.CatalogEnvelope{}, err
	}
	defer download.Close()
	return download.Page(ctx, request)
}

func (d *CatalogDownload) Page(ctx context.Context, request CatalogPageRequest) (model.CatalogEnvelope, error) {
	if d.format != "catalog" {
		return model.CatalogEnvelope{}, ErrCatalogAuthentication
	}
	ctx, cancel := context.WithDeadline(ctx, d.deadline)
	defer cancel()
	result := model.CatalogEnvelope{Version: 1, Items: []model.CatalogItem{}}
	shareID := d.shareID
	if request.Limit < 0 || request.Limit > 1000 || (request.Cursor != "" && request.Checkpoint != "") {
		return result, ErrCatalogCursor
	}
	tx, err := d.store.pool.Begin(ctx)
	if err != nil {
		return result, postgres.Wrap("begin catalogue export", err)
	}
	defer postgres.Rollback(tx)
	var share model.Share
	var entities []byte
	// Recheck current policy for every page, including authenticated old cursors.
	// Serialize permission changes with the export, never with network writes.
	err = tx.QueryRow(ctx, `SELECT s.enabled,s.scope,s.source_ids,s.fields,s.revision,s.catalog_entities FROM aiosources.shares s JOIN aiosources.share_requests r ON r.share_id=s.id WHERE s.id=$1 AND s.enabled AND s.revision=$2 AND (s.expires_at IS NULL OR s.expires_at>clock_timestamp()) AND r.id=$3 AND r.lease_until>clock_timestamp() FOR UPDATE OF s`, shareID, d.revision, d.id).Scan(&share.Enabled, &share.Scope, &share.SourceIDs, &share.Fields, &share.Revision, &entities)
	if errors.Is(err, pgx.ErrNoRows) {
		return result, ErrCatalogAuthentication
	}
	if err != nil {
		return result, postgres.Wrap("authorize catalogue export", err)
	}
	if err = json.Unmarshal(entities, &share.CatalogEntities); err != nil {
		return result, err
	}
	result, err = catalogExportPage(ctx, tx, share, shareID, request)
	if err != nil {
		return result, err
	}
	more := result.NextCursor != ""
	if _, err := tx.Exec(ctx, `UPDATE aiosources.shares SET last_access_at=clock_timestamp(),last_sync_at=CASE WHEN $2 THEN clock_timestamp() ELSE last_sync_at END WHERE id=$1`, shareID, !more && !request.Head); err != nil {
		return result, postgres.Wrap("record catalogue access", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return result, postgres.Wrap("finish catalogue export", err)
	}
	if err := d.Validate(ctx); err != nil {
		return model.CatalogEnvelope{}, err
	}
	return result, nil
}

// One projection and continuation contract serves named and public catalogs.
// Authentication and admission remain the caller's responsibility.
func catalogExportPage(ctx context.Context, tx pgx.Tx, share model.Share, shareID string, request CatalogPageRequest) (model.CatalogEnvelope, error) {
	result := model.CatalogEnvelope{Version: 1, Items: []model.CatalogItem{}}
	if request.Limit < 0 || request.Limit > 1000 || (request.Cursor != "" && request.Checkpoint != "") {
		return result, ErrCatalogCursor
	}
	var err error
	if !request.Entities.Empty() {
		result.Version = 2
		if request.Entities.HasTorrentDetails() {
			result.Version = 3
		}
		result.Entities = request.Entities.Intersect(share.CatalogEntities)
		result.Entities.Availability = result.Entities.Availability && slices.Contains(share.Fields, "info_hash")
	}
	var signingKey []byte
	var floor int64
	var initialized, entitySeedPending bool
	if err := tx.QueryRow(ctx, `SELECT i.instance_id,i.signing_key,r.floor,t.initialized,t.entity_seed_pending
 FROM aiosources.catalog_identity i
 JOIN aiosources.catalog_retention r ON r.singleton
 JOIN aiosources.catalog_tracking t ON t.singleton
 WHERE i.singleton FOR SHARE OF r`).Scan(&result.InstanceID, &signingKey, &floor, &initialized, &entitySeedPending); err != nil {
		return result, postgres.Wrap("read catalogue export state", err)
	}
	if !initialized || (result.Entities.Metadata && entitySeedPending) {
		return result, ErrCatalogPreparing
	}
	state := catalogToken{Version: catalogTokenVersion, InstanceID: result.InstanceID, ShareID: shareID, Revision: share.Revision, Kind: "page", Mode: "full", Limit: request.Limit, Requested: request.Entities, Entities: result.Entities}
	if state.Limit == 0 {
		state.Limit = 100
	}
	if request.Cursor != "" {
		state, err = parseCatalogToken(signingKey, request.Cursor)
		if err != nil || state.Kind != "page" || state.InstanceID != result.InstanceID || state.ShareID != shareID || state.Revision != share.Revision || (state.Mode != "full" && state.Mode != "incremental") || state.Limit < 1 || state.Limit > 1000 || (request.Limit != 0 && request.Limit != state.Limit) || (state.Mode == "full" && state.Low != 0) || (state.Phase == "" && state.After < 1) || state.After > state.High || state.Requested != request.Entities || state.Entities != result.Entities || state.AuxHigh > state.AuxUpper {
			return result, ErrCatalogCursor
		}
		if state.Version != catalogTokenVersion {
			return result, ErrCatalogExpired
		}
	} else {
		if request.Checkpoint != "" {
			checkpoint, parseErr := parseCatalogToken(signingKey, request.Checkpoint)
			if parseErr != nil || checkpoint.Kind != "checkpoint" || checkpoint.InstanceID != result.InstanceID || checkpoint.ShareID != shareID || checkpoint.Revision > share.Revision || checkpoint.Low != 0 || checkpoint.DetailsLow != 0 || checkpoint.Mode != "" || checkpoint.Limit != 0 || checkpoint.After != 0 || checkpoint.Phase != "" || checkpoint.AuxAfter != 0 || checkpoint.AuxIdentity != "" || checkpoint.AuxUpper != 0 {
				return result, ErrCatalogCursor
			}
			// An authentic older scope or identity-domain version is authoritative-full,
			// never an incremental continuation that might retain stale identities or
			// previously allowed sources.
			if checkpoint.Revision == share.Revision && checkpoint.Version == catalogTokenVersion {
				state.Mode = "incremental"
				state.Low = checkpoint.High
				if checkpoint.Requested == state.Requested && checkpoint.Entities == state.Entities {
					state.AuxLow = checkpoint.AuxHigh
				}
				// Detail permissions govern the exact local torrent mirror. Refresh
				// it when these choices change so deselected facts cannot remain.
				if checkpoint.Requested.TorrentDetails() != state.Requested.TorrentDetails() || checkpoint.Entities.TorrentDetails() != state.Entities.TorrentDetails() {
					state.Mode, state.Low, state.AuxLow = "full", 0, 0
				} else if state.Entities.HasTorrentDetails() {
					state.DetailsLow = checkpoint.AuxHigh
				}
			}
		}
		if err := tx.QueryRow(ctx, "SELECT GREATEST(COALESCE(MAX(sequence),0),$1::bigint) FROM aiosources.catalog_journal", floor).Scan(&state.High); err != nil {
			return result, postgres.Wrap("capture catalogue publication boundary", err)
		}
		if !state.Entities.Empty() {
			if err = tx.QueryRow(ctx, `SELECT GREATEST(pg_snapshot_xmin(pg_current_snapshot())::text::bigint-1,0),GREATEST(pg_snapshot_xmax(pg_current_snapshot())::text::bigint-1,0)`).Scan(&state.AuxHigh, &state.AuxUpper); err != nil {
				return result, err
			}
			state.CacheBefore = time.Now().UTC()
			if state.AuxLow > state.AuxHigh || state.DetailsLow > state.AuxHigh {
				return result, ErrCatalogCursor
			}
		}
		if state.Low > state.High {
			return result, ErrCatalogCursor
		}
	}
	if request.Cursor != "" && state.High < floor {
		return result, ErrCatalogExpired
	}
	if state.Mode == "incremental" && state.Low < floor {
		if request.Cursor != "" {
			return result, ErrCatalogExpired
		}
		state.Mode, state.Low, state.AuxLow, state.DetailsLow = "full", 0, 0, 0
	}
	result.Mode = state.Mode
	more := false
	if state.Phase != "" {
		if state.Phase == "availability" {
			more, err = catalogAvailabilityPage(ctx, tx, share, &state, &result)
		} else if state.Phase == "details" {
			more, err = catalogDetailsPage(ctx, tx, share, &state, &result)
		} else {
			more, err = catalogEntityPage(ctx, tx, share, &state, &result)
		}
		if err != nil {
			return result, err
		}
		if !more {
			more = nextCatalogPhase(&state)
		}
	} else {
		limit := state.Limit
		if state.Entities.HasTorrentDetails() {
			limit = min(limit, 100)
		}
		query := catalogFullPageSQL
		args := []any{state.High, share.Scope == "all", share.SourceIDs, state.After, limit + 1}
		if state.Mode == "incremental" {
			query = catalogIncrementalPageSQL
			args = append(args, state.Low)
		}
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return result, postgres.Wrap("read catalogue page", err)
		}
		var keys []catalogLocalKey
		pageBytes := 0
		for rows.Next() {
			if len(result.Items) == limit {
				more = true
				break
			}
			var item model.CatalogItem
			var origin, fields []byte
			var key catalogLocalKey
			previousAfter := state.After
			if err := rows.Scan(&origin, &fields, &item.Deleted, &state.After, &key.provider, &key.source); err != nil {
				rows.Close()
				return result, postgres.Wrap("read catalogue item", err)
			}
			if err := json.Unmarshal(origin, &item.Origin); err != nil {
				rows.Close()
				return result, errors.New("could not decode catalogue provenance")
			}
			item.ID = model.CatalogItemID(item.Origin)
			if !item.Deleted {
				item.Fields, err = projectCatalogFields(fields, share.Fields)
				if err != nil {
					rows.Close()
					return result, err
				}
			}
			encoded, encodeErr := json.Marshal(item)
			if encodeErr != nil {
				rows.Close()
				return result, encodeErr
			}
			if len(encoded) > 6<<20 {
				rows.Close()
				return result, errors.New("catalog entry exceeds the page size limit")
			}
			if pageBytes+len(encoded) > 6<<20 && len(result.Items) > 0 {
				state.After = previousAfter
				more = true
				break
			}
			pageBytes += len(encoded)
			result.Items = append(result.Items, item)
			keys = append(keys, key)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return result, postgres.Wrap("read catalogue page", err)
		}
		if state.Entities.HasTorrentDetails() {
			if err = enrichCatalogItems(ctx, tx, share, state.Entities, result.Items, keys); err != nil {
				return result, err
			}
		}
		if !more {
			more = nextCatalogPhase(&state)
		}
	}
	if more {
		result.NextCursor, err = signCatalogToken(signingKey, state)
	} else {
		result.Checkpoint, err = signCatalogToken(signingKey, catalogToken{Version: catalogTokenVersion, InstanceID: result.InstanceID, ShareID: shareID, Revision: share.Revision, Kind: "checkpoint", High: state.High, Requested: state.Requested, Entities: state.Entities, AuxHigh: state.AuxHigh})
	}
	if err != nil {
		return result, err
	}
	return result, nil
}

func nextCatalogPhase(state *catalogToken) bool {
	switch state.Phase {
	case "":
		if state.Entities.HasTorrentDetails() && state.Mode == "incremental" {
			state.Phase = "details"
			break
		}
		fallthrough
	case "details":
		if state.Entities.Metadata {
			state.Phase = "entities"
			break
		}
		fallthrough
	case "entities":
		if state.Entities.Availability {
			state.Phase = "availability"
			state.CacheBefore = time.Now().UTC()
			break
		}
		fallthrough
	default:
		return false
	}
	state.AuxAfter, state.AuxIdentity = 0, ""
	return true
}
