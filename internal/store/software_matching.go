package store

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/software"
	"github.com/theo-bnts/aiosources/internal/store/internal/metadata"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func matchedSoftwareKind(record model.AIORecord, work *model.AIOWork) string {
	if work != nil && work.Type != "software" {
		return ""
	}
	kind := software.ParseRecord(record).Kind
	if kind == "" && work != nil && work.Type == "software" {
		return "pc"
	}
	return kind
}

// Software candidate discovery checks canonical software_key and cross-source
// external identifiers (WinGet ID, Homebrew Cask, NVD CPE) before exact/trigram
// title and alias matches. Never prefix % or similarity() with public. so
// isolated search_path tests remain compatible.
const softwareCandidateIDsSQL = `WITH candidate_ids AS (
 SELECT id FROM aiosources.aio_works WHERE $2<>'' AND media_type='software' AND software_key<>'' AND software_key=aiosources.sw_resolve_key($2)
 UNION SELECT w.id FROM aiosources.sw_external_ids e JOIN aiosources.aio_works w ON w.media_type='software' AND w.software_key<>'' AND w.software_key=e.software_key
  WHERE $3<>'' AND e.kind='winget_id' AND e.external_lower=lower($3)
 UNION SELECT w.id FROM aiosources.sw_external_ids e JOIN aiosources.aio_works w ON w.media_type='software' AND w.software_key<>'' AND w.software_key=e.software_key
  WHERE $4<>'' AND e.kind='homebrew_cask' AND e.external_lower=lower($4)
 UNION SELECT w.id FROM aiosources.sw_external_ids e JOIN aiosources.aio_works w ON w.media_type='software' AND w.software_key<>'' AND w.software_key=e.software_key
  WHERE $5<>'' AND e.kind='nvd_cpe' AND e.external_lower=lower($5)
 UNION SELECT id FROM aiosources.aio_works WHERE $2='' AND $3='' AND $4='' AND $5='' AND media_type='software' AND software_normalized<>'' AND (
  software_normalized=ANY($6::text[]) OR (NOT $7::boolean AND $1<>'' AND software_normalized % $1)
 )
 UNION SELECT t.work_id FROM aiosources.aio_titles t JOIN aiosources.aio_works w ON w.id=t.work_id
  WHERE $2='' AND $3='' AND $4='' AND $5='' AND w.media_type='software' AND (
   t.normalized=ANY($6::text[]) OR (NOT $7::boolean AND $1<>'' AND t.normalized % $1)
  )
 UNION SELECT w.id FROM aiosources.sw_aliases a JOIN aiosources.aio_works w ON w.media_type='software' AND w.software_key<>'' AND w.software_key=a.software_key
  WHERE $2='' AND $3='' AND $4='' AND $5='' AND a.normalized<>'' AND (
   a.normalized=ANY($6::text[]) OR (NOT $7::boolean AND $1<>'' AND a.normalized % $1)
  )
)
SELECT ` + metadata.WorkColumns + ` FROM candidate_ids c
CROSS JOIN LATERAL (SELECT * FROM aiosources.aio_works WHERE id=c.id OFFSET 0) w
WHERE w.media_type='software' AND NOT w.adult
ORDER BY w.id LIMIT 101`

func searchSoftwareCandidates(ctx context.Context, tx pgx.Tx, f model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
	titles := []string{}
	for _, t := range append(slices.Clone(f.Titles), f.Title) {
		n := model.NormalizeTitle(t)
		if n != "" && !slices.Contains(titles, n) {
			titles = append(titles, n)
		}
	}
	rows, err := tx.Query(ctx, softwareCandidateIDsSQL, f.Title, f.SoftwareKey, f.WinGetID, f.HomebrewCask, f.NVDCPE, titles, f.ExactOnly)
	if err != nil {
		return nil, false, postgres.Wrap("find software candidates", err)
	}
	defer rows.Close()
	out := []model.AIOWork{}
	for rows.Next() {
		w, e := metadata.ScanWork(rows)
		if e != nil {
			return nil, false, postgres.Wrap("read software candidate", e)
		}
		out = append(out, w)
		if len(out) > aioCandidateLimit {
			break
		}
	}
	return out, len(out) > aioCandidateLimit, postgres.Wrap("find software candidates", rows.Err())
}
