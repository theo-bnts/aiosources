package store

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/music"
	"github.com/theo-bnts/aiosources/internal/software"
	"github.com/theo-bnts/aiosources/internal/store/internal/catalog"
	"github.com/theo-bnts/aiosources/internal/store/internal/metadata"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

const reviewColumns = `active,revision,fingerprint,media_type,tmdb_id,season,episode,override_episode,updated_at,openlibrary_id,igdb_id,musicbrainz_id,software_key`

func readAIOReview(ctx context.Context, tx pgx.Tx, record model.AIORecord) (*model.AIOMatchReview, error) {
	var review model.AIOMatchReview
	err := tx.QueryRow(ctx, `SELECT `+reviewColumns+`,evidence_fingerprint<>md5(aiosources.aio_review_evidence(t.fields)::text) FROM aiosources.aio_match_reviews r JOIN aiosources.torrents t USING(provider_id,source_id) WHERE r.provider_id=$1 AND r.source_id=$2`, record.Provider, record.SourceID).Scan(&review.Active, &review.Revision, &review.Fingerprint, &review.Type, &review.TMDB, &review.Season, &review.Episode, &review.OverrideEpisode, &review.UpdatedAt, &review.OpenLibrary, &review.IGDB, &review.MusicBrainz, &review.SoftwareKey, &review.SourceChanged)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &review, postgres.Wrap("read identification review", err)
}

func (s *Store) AIOReviewDetail(ctx context.Context, occurrence string, locales ...string) (model.AIOReviewDetail, error) {
	var detail model.AIOReviewDetail
	if !ValidOccurrenceID(occurrence) {
		return detail, model.ErrNotFound
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return detail, postgres.Wrap("begin identification review", err)
	}
	defer postgres.Rollback(tx)
	detail.Record, err = catalog.ScanRecord(tx.QueryRow(ctx, `SELECT `+catalog.RecordColumns+` FROM aiosources.torrents t WHERE occurrence_id=$1`, occurrence))
	if errors.Is(err, pgx.ErrNoRows) {
		return detail, model.ErrNotFound
	}
	if err != nil {
		return detail, postgres.Wrap("read review torrent", err)
	}
	if detail.Review, err = readAIOReview(ctx, tx, detail.Record); err != nil {
		return detail, err
	}
	args := []any{detail.Record.Provider, detail.Record.SourceID, detail.Record.Fingerprint}
	if detail.Work, err = readReviewWork(ctx, tx, `aiosources.aio_matches m JOIN aiosources.aio_works w ON w.id=m.work_id WHERE m.provider_id=$1 AND m.source_id=$2 AND NOT w.adult AND m.status='matched' AND m.fingerprint=$3 AND m.revision=w.revision AND NOT EXISTS(SELECT 1 FROM aiosources.aio_pending_identifications q WHERE q.provider_id=m.provider_id AND q.source_id=m.source_id)`, args, locales); err != nil {
		return detail, err
	}
	// A changed source suspends the manual choice: show what it was.
	if detail.Work == nil && detail.Review != nil && detail.Review.Active && detail.Review.SourceChanged {
		if detail.PreviousWork, err = readReviewWork(ctx, tx, reviewedWorkSQL, reviewedWorkArgs(detail.Review), locales); err != nil {
			return detail, err
		}
	}
	return detail, postgres.Wrap("finish identification review", tx.Commit(ctx))
}

// readReviewWork reads one work with its title in the requested language.
func readReviewWork(ctx context.Context, tx pgx.Tx, from string, args []any, locales []string) (*model.AIOWork, error) {
	columns := strings.Replace(metadata.WorkColumns, "w.display_title", catalog.TitleLabel("$"+strconv.Itoa(len(args)+1), "NULL"), 1)
	w, err := metadata.ScanWork(tx.QueryRow(ctx, `SELECT `+columns+` FROM `+from, append(args, reviewLocale(locales))...))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, postgres.Wrap("read identified work", err)
	}
	compactReviewWork(&w)
	return &w, nil
}

func reviewLocale(locales []string) string {
	if len(locales) > 0 && locales[0] != "" {
		return locales[0]
	}
	return "en"
}

// Episodes and season years are used internally, but the chooser needs only
// titles, dates and verified identifiers. Keep even very long series compact.
func compactReviewWork(w *model.AIOWork) {
	w.Titles = w.Titles[:min(6, len(w.Titles))]
	w.SeasonYears, w.EpisodeYears = nil, nil
}

var reviewIMDb = regexp.MustCompile(`^tt[0-9]{1,15}$`)
var reviewNumeric = regexp.MustCompile(`^[0-9]{1,15}$`)

func (s *Store) AIOReviewCandidates(ctx context.Context, query, normalized, kind string, filters ...model.CatalogSearchFilters) ([]model.AIOWork, error) {
	out := []model.AIOWork{}
	if utf8.RuneCountInString(query) > model.ReviewQueryLimit {
		return out, model.NewValidationError("Search with at most 200 characters.")
	}
	query = catalog.NormalizeCatalogIdentity(query, false)
	if !model.ValidSelection(kind, func(value string) bool {
		return value == "movie" || value == "tv" || value == "book" || value == "game" || value == "software" || value == "music"
	}) {
		return out, model.ErrInvalid
	}
	if len([]rune(normalized)) < 3 && !reviewIMDb.MatchString(query) && !reviewNumeric.MatchString(query) && software.CanonicalSoftwareKey(query) == "" && software.NVDCPE(query) == "" && software.WinGetID(query) == "" && music.MBID(query) == "" && music.WikidataID(query) == "" && music.DiscogsID(query) == "" {
		return out, model.NewValidationError("Enter at least three letters or digits, or an identifier, to search.")
	}
	filter := model.CatalogSearchFilters{Language: "en"}
	if len(filters) > 0 {
		filter = filters[0]
	}
	if filter.Year != 0 && (filter.Year < 1000 || filter.Year > 9999) {
		return out, model.ErrInvalid
	}
	args, matching, anchor := catalog.WordFilter(normalized, []any{query, normalized, kind, filter.Year, filter.Language})
	if matching == "" {
		matching = "FALSE"
	}
	args, wordStarts := catalog.WordStartFilter(normalized, args)
	bookExtras := ""
	if kind == "" || slices.Contains(model.SelectionValues(kind), "book") {
		bookExtras = catalog.BookCatalogCandidates("$1", "$2", matching, anchor, wordStarts)
	}
	softwareExtras := ""
	if kind == "" || slices.Contains(model.SelectionValues(kind), "software") {
		softwareExtras = catalog.SoftwareCatalogCandidates("$1", "$2", matching, wordStarts)
	}
	musicExtras := ""
	if kind == "" || slices.Contains(model.SelectionValues(kind), "music") {
		var ids catalog.MusicIdentifiers
		ids, args = catalog.BindMusicIdentifiers("$1", query, args)
		musicExtras = catalog.MusicCatalogCandidates(ids, "$2")
	}
	alias := catalog.QueryAlias(matching, "$2")
	columns := strings.Replace(metadata.WorkColumns, "w.display_title", catalog.TitleLabel("$5", alias), 1)
	rows, err := s.pool.Query(ctx, `WITH candidates AS (
 `+catalog.WorkIdentifierCandidates("$1", query)+`
 UNION ALL SELECT work_id,`+catalog.TitlePrecisionSQL("normalized", "$2", wordStarts)+`,public.similarity($2,normalized) FROM aiosources.aio_titles WHERE `+matching+bookExtras+softwareExtras+musicExtras+`
), ranked AS(SELECT id,max(precision) AS precision,max(relevance) AS relevance FROM candidates GROUP BY id)
 SELECT `+columns+` FROM (
 SELECT w.id,c.precision,c.relevance FROM ranked c JOIN aiosources.aio_works w ON w.id=c.id
 WHERE NOT w.adult AND ($3='' OR w.media_type=ANY(string_to_array($3,','))) AND ($4::int=0 OR `+catalog.YearFilter("$4::int")+`)
 ORDER BY c.precision DESC,c.relevance DESC,w.id LIMIT `+strconv.Itoa(model.ReviewCandidateLimit)+`
) page JOIN aiosources.aio_works w ON w.id=page.id ORDER BY page.precision DESC,page.relevance DESC,w.id`, args...)
	if err != nil {
		return out, postgres.Wrap("search review candidates", err)
	}
	defer rows.Close()
	for rows.Next() {
		w, err := metadata.ScanWork(rows)
		if err != nil {
			return out, postgres.Wrap("read review candidate", err)
		}
		compactReviewWork(&w)
		out = append(out, w)
	}
	return out, postgres.Wrap("search review candidates", rows.Err())
}

// The saved identifier may have been merged into another entry since the review.
const reviewedWorkSQL = `aiosources.aio_works w WHERE media_type=$1 AND ((media_type='book' AND (openlibrary_id=aiosources.ol_resolve($3) OR openlibrary_id=(SELECT aiosources.ol_resolve(e.work_keys[1]) FROM aiosources.ol_editions e WHERE e.id=aiosources.ol_resolve($3) AND cardinality(e.work_keys)=1)) AND openlibrary_id<>'') OR (media_type IN ('movie','tv') AND tmdb_id=$2) OR (media_type='game' AND igdb_id=$4 AND igdb_id<>'') OR (media_type='software' AND software_key=aiosources.sw_resolve_key($6) AND software_key<>'') OR (media_type='music' AND musicbrainz_id=aiosources.mb_resolve_rg($5) AND musicbrainz_id<>'')) AND NOT adult`

func reviewedWorkArgs(review *model.AIOMatchReview) []any {
	return []any{review.Type, review.TMDB, review.OpenLibrary, review.IGDB, review.MusicBrainz, review.SoftwareKey}
}

// Caller owns the metadata generation lock and the torrent row lock. A source
// edit never silently carries a reviewed decision over to different evidence.
func reviewedAIOResult(ctx context.Context, tx pgx.Tx, record model.AIORecord, review *model.AIOMatchReview) (*model.AIOMatchResult, error) {
	if review == nil || !review.Active {
		return nil, nil
	}
	result := &model.AIOMatchResult{Record: record, Status: "ambiguous", Reason: "reviewed information unavailable"}
	if review.SourceChanged {
		result.Reason = "reviewed source changed"
		return result, nil
	}
	w, err := metadata.ScanWork(tx.QueryRow(ctx, `SELECT `+metadata.WorkColumns+` FROM `+reviewedWorkSQL, reviewedWorkArgs(review)...))
	if errors.Is(err, pgx.ErrNoRows) {
		return result, nil
	}
	if err != nil {
		return nil, postgres.Wrap("verify reviewed information", err)
	}
	result.Status, result.Reason, result.Work = "matched", "manually reviewed", &w
	result.Record.IdentificationType = w.Type
	return result, nil
}

func (s *Store) SaveAIOReview(ctx context.Context, occurrence string, input model.AIOReviewInput) error {
	if !ValidOccurrenceID(occurrence) || len(input.Fingerprint) != 32 || input.Revision < 0 ||
		(input.Automatic && (input.WorkID != 0 || input.WorkRevision != 0 || input.OverrideEpisode || input.Season != nil || input.Episode != nil)) ||
		(!input.Automatic && (input.WorkID < 1 || input.WorkRevision < 1)) ||
		(!input.OverrideEpisode && (input.Season != nil || input.Episode != nil)) ||
		(input.Season != nil && (*input.Season < 0 || *input.Season > 999)) ||
		(input.Episode != nil && (*input.Episode < 1 || *input.Episode > 99999 || input.Season == nil)) {
		return model.ErrInvalid
	}
	err := postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin review correction", err)
		}
		defer postgres.Rollback(tx)
		if err = postgres.JoinCatalogPolicy(ctx, tx); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR SHARE`); err != nil {
			return postgres.Wrap("lock reviewed information", err)
		}
		record, err := catalog.ScanRecord(tx.QueryRow(ctx, `SELECT `+catalog.RecordColumns+` FROM aiosources.torrents t WHERE occurrence_id=$1 FOR UPDATE`, occurrence))
		if errors.Is(err, pgx.ErrNoRows) {
			return model.ErrNotFound
		}
		if err != nil {
			return postgres.Wrap("lock review torrent", err)
		}
		if record.Fingerprint != input.Fingerprint {
			return model.ErrConflict
		}
		review, err := readAIOReview(ctx, tx, record)
		if err != nil {
			return err
		}
		version := int64(0)
		if review != nil {
			version = review.Revision
		}
		if version != input.Revision {
			return model.ErrConflict
		}
		var prevWorkID *int64
		if err = tx.QueryRow(ctx, `SELECT work_id FROM aiosources.aio_matches WHERE provider_id=$1 AND source_id=$2`, record.Provider, record.SourceID).Scan(&prevWorkID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return postgres.Wrap("read previous identification match", err)
		}
		affectedWorks := []int64{}
		if prevWorkID != nil && *prevWorkID > 0 {
			affectedWorks = append(affectedWorks, *prevWorkID)
		}
		if input.Automatic {
			if review == nil || !review.Active {
				return model.ErrConflict
			}
			if _, err = tx.Exec(ctx, `UPDATE aiosources.aio_match_reviews SET active=FALSE,revision=revision+1,updated_at=now() WHERE provider_id=$1 AND source_id=$2`, record.Provider, record.SourceID); err != nil {
				return postgres.Wrap("undo identification review", err)
			}
			if _, err = tx.Exec(ctx, `INSERT INTO aiosources.aio_match_queue(provider_id,source_id) VALUES($1,$2) ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1`, record.Provider, record.SourceID); err != nil {
				return postgres.Wrap("queue automatic identification", err)
			}
		} else {
			w, err := metadata.ScanWork(tx.QueryRow(ctx, `SELECT `+metadata.WorkColumns+` FROM aiosources.aio_works w WHERE id=$1 AND NOT adult`, input.WorkID))
			if errors.Is(err, pgx.ErrNoRows) {
				return model.ErrConflict
			}
			if err != nil {
				return postgres.Wrap("verify review candidate", err)
			}
			if w.Revision != input.WorkRevision {
				return model.ErrConflict
			}
			if w.Type != "tv" && (input.Season != nil || input.Episode != nil) {
				return model.ErrInvalid
			}
			if _, err = tx.Exec(ctx, `INSERT INTO aiosources.aio_match_reviews(provider_id,source_id,fingerprint,evidence_fingerprint,media_type,tmdb_id,override_episode,season,episode,openlibrary_id,igdb_id,musicbrainz_id,software_key)
 SELECT $1,$2,$3,md5(aiosources.aio_review_evidence(fields)::text),$4,$5,$6,$7,$8,$9,$10,$11,$12 FROM aiosources.torrents WHERE provider_id=$1 AND source_id=$2
 ON CONFLICT(provider_id,source_id) DO UPDATE SET active=TRUE,revision=aiosources.aio_match_reviews.revision+1,fingerprint=EXCLUDED.fingerprint,evidence_fingerprint=EXCLUDED.evidence_fingerprint,media_type=EXCLUDED.media_type,tmdb_id=EXCLUDED.tmdb_id,openlibrary_id=EXCLUDED.openlibrary_id,igdb_id=EXCLUDED.igdb_id,musicbrainz_id=EXCLUDED.musicbrainz_id,software_key=EXCLUDED.software_key,override_episode=EXCLUDED.override_episode,season=EXCLUDED.season,episode=EXCLUDED.episode,updated_at=now()`, record.Provider, record.SourceID, record.Fingerprint, w.Type, w.TMDB, input.OverrideEpisode, input.Season, input.Episode, w.OpenLibrary, w.IGDB, w.MusicBrainz, w.SoftwareKey); err != nil {
				return postgres.Wrap("save identification review", err)
			}
			if err = postgres.LockCatalogEntityWrites(ctx, tx); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason,book_kind,music_kind,software_kind,media_hint)
 VALUES($1,$2,$3,$4,$5,'matched','manually reviewed',$6,$7,$8,$9) ON CONFLICT(provider_id,source_id) DO UPDATE SET fingerprint=EXCLUDED.fingerprint,work_id=EXCLUDED.work_id,revision=EXCLUDED.revision,status='matched',reason='manually reviewed',book_kind=EXCLUDED.book_kind,music_kind=EXCLUDED.music_kind,software_kind=EXCLUDED.software_kind,media_hint=EXCLUDED.media_hint,updated_at=now()`, record.Provider, record.SourceID, record.Fingerprint, w.ID, w.Revision, matchedBookKind(record, &w), matchedMusicKind(record, &w), matchedSoftwareKind(record, &w), w.Type); err != nil {
				return postgres.Wrap("publish reviewed identification", err)
			}
			if _, err = tx.Exec(ctx, `DELETE FROM aiosources.aio_match_queue WHERE provider_id=$1 AND source_id=$2`, record.Provider, record.SourceID); err != nil {
				return postgres.Wrap("finish reviewed identification", err)
			}
			if w.ID > 0 {
				affectedWorks = append(affectedWorks, w.ID)
			}
			if input.Season != nil && w.Type == "tv" {
				if err = requestAIOSeasons(ctx, tx, []model.AIOSeasonRequest{{TMDB: w.TMDB, Season: *input.Season}}); err != nil {
					return postgres.Wrap("queue reviewed season", err)
				}
			}
		}
		if err = enqueueReleaseCorrespondencesTx(ctx, tx, affectedWorks, []string{record.Hash}); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO aiosources.activity_logs(event_id,level,kind,message,provider_id,service,data)
 VALUES('review-'||$1||'-'||($2::bigint)::text,'info','metadata.identification_reviewed',$3,$4,'',jsonb_build_object('automatic',$5::boolean))`, occurrence, version+1, map[bool]string{true: "Identification returned to automatic matching.", false: "Identification reviewed and corrected."}[input.Automatic], record.Provider, input.Automatic)
		if err != nil {
			return postgres.Wrap("record identification correction", err)
		}
		return postgres.Wrap("commit identification correction", tx.Commit(ctx))
	})
	if err != nil {
		return err
	}
	s.invalidateDecisionCounts()
	return nil
}
