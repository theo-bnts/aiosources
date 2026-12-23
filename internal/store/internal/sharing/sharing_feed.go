package sharing

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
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
	Protocol   int // Newest envelope version the receiver announced.
	Limit      int
	Cursor     string
	Checkpoint string
	Head       bool
}

// TokenVersion identifies the continuation token format and catalog
// item identity domain. Bumping to 2 after switching CatalogItemID to the
// AIOSources v2 domain ensures peers holding pre-cutover v1 checkpoints get a
// clean authoritative full sync rather than duplicate rows or missed deletes.
const TokenVersion = 2

// pageVersion marks page cursors whose After follows the changes of a delta.
// Earlier delta cursors followed the returned copies and could repeat an item.
const pageVersion = 3

type Token struct {
	Requested   model.CatalogEntities `json:"requested,omitzero"`
	Entities    model.CatalogEntities `json:"entities,omitzero"`
	Protocol    int                   `json:"protocol,omitempty"`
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

func SignToken(key []byte, value Token) (string, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("scraper.catalog.continuation.v1\x00"))
	_, _ = mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func ParseToken(key []byte, raw string) (Token, error) {
	var value Token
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
	if err := decoder.Decode(&value); err != nil || value.Version < 1 || value.Version > pageVersion || value.Revision < 1 || value.High < 0 || value.Low < 0 || value.Low > value.High || value.AuxLow < 0 || value.AuxHigh < value.AuxLow || value.DetailsLow < 0 || value.DetailsLow > value.AuxHigh || value.AuxAfter < 0 || value.AuxAfter > value.AuxUpper || (value.Phase != "" && value.Phase != "entities" && value.Phase != "availability" && value.Phase != "details") {
		return Token{}, ErrCatalogCursor
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return Token{}, ErrCatalogCursor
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

// Walk the changes in journal order and stop as soon as the page is full. Only
// the last change of each origin counts, so an origin changed again later waits
// for that change and is returned once. Its latest local copies are resolved at
// the immutable high-water mark. Picking a live authorized copy before a
// tombstone prevents deleting an origin that is still present through another
// permitted provider. The delta includes an old identity on change.
const CatalogIncrementalPageSQL = `
SELECT touched.origin,chosen.fields,chosen.deleted,touched.sequence,chosen.provider_id,chosen.source_id
FROM (
    SELECT origin,sequence FROM aiosources.catalog_journal
    WHERE sequence>GREATEST($4::bigint,$6::bigint) AND sequence<=$1 AND ($2 OR provider_id=ANY($3::text[]))
    ORDER BY sequence OFFSET 0
) touched
CROSS JOIN LATERAL (
    SELECT provider_id,source_id,fields,deleted FROM (
        SELECT DISTINCT ON (provider_id,source_id) provider_id,source_id,fields,deleted,sequence
        FROM (
            SELECT provider_id,source_id,fields,deleted,sequence FROM aiosources.catalog_journal
            WHERE origin=touched.origin AND sequence<=$1 AND ($2 OR provider_id=ANY($3::text[]))
            UNION ALL
            SELECT provider_id,source_id,fields,deleted,sequence FROM aiosources.catalog_baselines
            WHERE origin=touched.origin AND sequence<=$1 AND ($2 OR provider_id=ANY($3::text[]))
        ) states ORDER BY provider_id,source_id,sequence DESC
    ) copies ORDER BY deleted,sequence DESC LIMIT 1
) chosen
WHERE NOT EXISTS (
    SELECT 1 FROM aiosources.catalog_journal newer
    WHERE newer.origin=touched.origin AND newer.sequence>touched.sequence AND newer.sequence<=$1
      AND ($2 OR newer.provider_id=ANY($3::text[]))
    OFFSET 0
)
ORDER BY touched.sequence
LIMIT $5`

// Version 5 shares identifiers that earlier receivers refuse, so it is used only
// for a receiver that announced it.
func envelopeVersion(requested, effective model.CatalogEntities, protocol int) int {
	switch {
	case effective.Identifiers && protocol >= 5:
		return 5
	case requested.UsesV4() || effective.UsesV4():
		return 4
	case requested.HasTorrentDetails():
		return 3
	case !requested.Empty() || !effective.Empty():
		return 2
	default:
		return 1
	}
}

// One projection and continuation contract serves named and public catalogs.
// Authentication and admission remain the caller's responsibility.
func ExportPage(ctx context.Context, tx pgx.Tx, share model.Share, cacheRequiresTorrent bool, request CatalogPageRequest) (model.CatalogEnvelope, error) {
	result := model.CatalogEnvelope{Items: []model.CatalogItem{}}
	if request.Limit < 0 || request.Limit > 1000 || (request.Cursor != "" && request.Checkpoint != "") {
		return result, ErrCatalogCursor
	}
	var err error
	requested := request.Entities.Normalize()
	effective := requested.Intersect(share.CatalogEntities).Normalize()
	if !effective.HasAny() {
		return result, ErrCatalogSelection
	}
	result.Version = envelopeVersion(requested, effective, request.Protocol)
	if result.Version > 1 {
		result.Entities = effective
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
	if (effective.IncludesTorrents() && !initialized) || (effective.Metadata && entitySeedPending) {
		return result, ErrCatalogPreparing
	}
	state := Token{Version: pageVersion, InstanceID: result.InstanceID, ShareID: share.ID, Revision: share.Revision, Kind: "page", Mode: "full", Limit: request.Limit, Requested: requested, Entities: result.Entities, Protocol: result.Version}
	if state.Limit == 0 {
		state.Limit = 100
	}
	if request.Cursor != "" {
		state, err = ParseToken(signingKey, request.Cursor)
		if err != nil || state.Kind != "page" || state.InstanceID != result.InstanceID || state.ShareID != share.ID || state.Revision != share.Revision || (state.Mode != "full" && state.Mode != "incremental") || state.Limit < 1 || state.Limit > 1000 || (request.Limit != 0 && request.Limit != state.Limit) || (state.Mode == "full" && state.Low != 0) || (state.Phase == "" && (!effective.IncludesTorrents() || state.After < 1)) || state.After > state.High || !state.Requested.Equal(requested) || !state.Entities.Equal(result.Entities) || state.AuxHigh > state.AuxUpper {
			return result, ErrCatalogCursor
		}
		if state.Version < TokenVersion || (state.Version < pageVersion && state.Mode == "incremental" && state.Phase == "") {
			return result, ErrCatalogExpired
		}
		// A traversal keeps the version of its first page.
		result.Version = envelopeVersion(requested, effective, min(request.Protocol, state.Protocol))
	} else {
		if request.Checkpoint != "" {
			checkpoint, parseErr := ParseToken(signingKey, request.Checkpoint)
			if parseErr != nil || checkpoint.Kind != "checkpoint" || checkpoint.InstanceID != result.InstanceID || checkpoint.ShareID != share.ID || checkpoint.Low != 0 || checkpoint.DetailsLow != 0 || checkpoint.Mode != "" || checkpoint.Limit != 0 || checkpoint.After != 0 || checkpoint.Phase != "" || checkpoint.AuxAfter != 0 || checkpoint.AuxIdentity != "" || checkpoint.AuxUpper != 0 {
				return result, ErrCatalogCursor
			}
			// Another authentic scope or identity-domain version is authoritative-full,
			// never an incremental continuation that might retain stale identities or
			// previously allowed sources. A restored database can be behind it.
			if checkpoint.Revision == share.Revision && checkpoint.Version == TokenVersion {
				state.Mode = "incremental"
				state.Low = checkpoint.High
				if checkpoint.Requested.Equal(state.Requested) && checkpoint.Entities.Equal(state.Entities) {
					state.AuxLow = checkpoint.AuxHigh
				}
				// Detail permissions, their version and torrent inclusion govern the exact local
				// torrent mirror. Refresh it when these choices change so deselected
				// facts or removed records cannot remain.
				if checkpoint.Entities.IncludesTorrents() != state.Entities.IncludesTorrents() || !checkpoint.Requested.TorrentDetails().Equal(state.Requested.TorrentDetails()) || !checkpoint.Entities.TorrentDetails().Equal(state.Entities.TorrentDetails()) || (checkpoint.Protocol >= 5) != (state.Protocol >= 5) {
					state.Mode, state.Low, state.AuxLow = "full", 0, 0
				} else if state.Entities.HasTorrentDetails() {
					state.DetailsLow = checkpoint.AuxHigh
				}
			}
		}
		if effective.IncludesTorrents() {
			if err := tx.QueryRow(ctx, "SELECT GREATEST(COALESCE(MAX(sequence),0),$1::bigint) FROM aiosources.catalog_journal", floor).Scan(&state.High); err != nil {
				return result, postgres.Wrap("capture catalogue publication boundary", err)
			}
		}
		if state.Entities.HasAuxiliary() {
			if err = tx.QueryRow(ctx, `SELECT GREATEST(pg_snapshot_xmin(pg_current_snapshot())::text::bigint-1,0),GREATEST(pg_snapshot_xmax(pg_current_snapshot())::text::bigint-1,0)`).Scan(&state.AuxHigh, &state.AuxUpper); err != nil {
				return result, postgres.Wrap("capture catalogue snapshot boundary", err)
			}
			state.CacheBefore = time.Now().UTC()
		}
		// A checkpoint ahead of this database was issued before a restore.
		if state.Low > state.High || max(state.AuxLow, state.DetailsLow) > state.AuxHigh {
			state.Mode, state.Low, state.AuxLow, state.DetailsLow = "full", 0, 0, 0
		}
		if !effective.IncludesTorrents() {
			nextCatalogPhase(&state)
		}
	}
	if effective.IncludesTorrents() && request.Cursor != "" && state.High < floor {
		return result, ErrCatalogExpired
	}
	if effective.IncludesTorrents() && state.Mode == "incremental" && state.Low < floor {
		if request.Cursor != "" {
			return result, ErrCatalogExpired
		}
		state.Mode, state.Low, state.AuxLow, state.DetailsLow = "full", 0, 0, 0
	}
	result.Mode = state.Mode
	more := false
	if state.Phase != "" {
		if state.Phase == "availability" {
			more, err = catalogAvailabilityPage(ctx, tx, share, cacheRequiresTorrent, &state, &result)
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
			query = CatalogIncrementalPageSQL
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
			if err = enrichCatalogItems(ctx, tx, share, state.Entities, result.Version, result.Items, keys); err != nil {
				return result, err
			}
		}
		if !more {
			more = nextCatalogPhase(&state)
		}
	}
	if more {
		result.NextCursor, err = SignToken(signingKey, state)
	} else {
		result.Checkpoint, err = SignToken(signingKey, Token{Version: TokenVersion, InstanceID: result.InstanceID, ShareID: share.ID, Revision: share.Revision, Kind: "checkpoint", High: state.High, Requested: state.Requested, Entities: state.Entities, Protocol: result.Version, AuxHigh: state.AuxHigh})
	}
	if err != nil {
		return result, err
	}
	return result, nil
}

func nextCatalogPhase(state *Token) bool {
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
