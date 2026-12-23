package aiosources

import (
	"cmp"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/software"
	"github.com/theo-bnts/aiosources/internal/store"
)

func (s *softwareSync) syncSoftwareNVD(ctx context.Context, h *operationHistory, state model.SoftwareStatus, gen int64, apiKey string, warnings *store.SoftwareWarnings, markImporting func() error) (bool, error) {
	if err := s.DB.Metadata.Software.SetSoftwarePhase(ctx, "nvd_meta"); err != nil {
		return false, err
	}
	h.checkpoint(ctx, "software_nvd_meta")
	meta, err := s.fetchNVDMeta(ctx, h)
	if err != nil {
		return false, err
	}
	h.run.Results["nvd_checked"] = 1

	now := time.Now().UTC()
	canIncremental := state.NVDChangesThrough != nil &&
		now.Sub(*state.NVDChangesThrough) <= software.MaxNVDIncrementalWindow

	// Skip NVD download when both meta hash and timestamp confirm no upstream changes.
	if canIncremental && meta.SHA256 != "" && meta.SHA256 == state.NVDSnapshotSHA256 &&
		(meta.LastModifiedAt == nil || !meta.LastModifiedAt.After(*state.NVDChangesThrough)) {
		return false, nil
	}

	if canIncremental {
		if err := s.DB.Metadata.Software.SetSoftwarePhase(ctx, "nvd_incremental"); err != nil {
			return false, err
		}
		h.checkpoint(ctx, "software_nvd_incremental")
		changed, err := s.syncSoftwareNVDIncremental(ctx, h, *state.NVDChangesThrough, now, gen, apiKey, warnings, markImporting)
		if err == nil {
			if changed {
				h.run.Results["nvd_incremental"] = 1
			}
			return changed, s.DB.Metadata.Software.SaveSoftwareCursors(ctx, store.SoftwareCursors{
				NVDSnapshot:       meta.LastModifiedRaw,
				NVDSnapshotSHA256: meta.SHA256,
				NVDSnapshotAt:     meta.LastModifiedAt,
				NVDChangesThrough: &now,
			})
		}
		if !errors.Is(err, errSoftwareIncrementalFallback) {
			return false, err
		}
		// Automatic fallback to full nvdcpe-2.0.tar.gz while existing catalog stays intact.
	}

	if err := s.DB.Metadata.Software.SetSoftwarePhase(ctx, "nvd_dump"); err != nil {
		return false, err
	}
	h.checkpoint(ctx, "software_nvd_dump")
	stats, err := s.streamSoftwareNVDDump(ctx, h, meta.SHA256, gen, markImporting)
	if err != nil {
		return false, err
	}
	if err = s.DB.Metadata.Software.PruneSoftwareSourceEntries(ctx, "nvd", gen); err != nil {
		return false, err
	}
	cursors := store.SoftwareCursors{
		NVDSnapshot:       meta.LastModifiedRaw,
		NVDSnapshotSHA256: cmp.Or(meta.SHA256, stats.ContentSHA256, stats.TarSHA256),
		NVDSnapshotAt:     meta.LastModifiedAt,
		NVDChangesThrough: cmp.Or(stats.LatestModified, meta.LastModifiedAt, &now),
		FullImport:        true,
	}
	h.run.Results["full_import"] = 1
	return true, s.DB.Metadata.Software.SaveSoftwareCursors(ctx, cursors)
}

func (s *softwareSync) fetchNVDMeta(ctx context.Context, h *operationHistory) (software.NVDMeta, error) {
	res, err := s.openCatalog(ctx, h, s.softwareRequest("software_nvd_meta", "NIST NVD feed metadata", s.softwareNVDMetaEndpoint()))
	if err != nil {
		return software.NVDMeta{}, err
	}
	defer res.close()
	if res.StatusCode != http.StatusOK {
		return software.NVDMeta{}, res.rejected()
	}
	meta, err := software.ParseNVDMeta(res.body)
	if err != nil {
		return software.NVDMeta{}, res.readFailure(ctx)
	}
	return meta, nil
}

func (s *softwareSync) streamSoftwareNVDDump(ctx context.Context, h *operationHistory, expectedSHA256 string, gen int64, markImporting func() error) (software.NVDDumpStats, error) {
	request := s.softwareRequest("software_nvd_dump", "NIST NVD CPE archive", s.softwareNVDDumpEndpoint())
	request.archive = true
	res, err := s.openCatalog(ctx, h, request)
	if err != nil {
		return software.NVDDumpStats{}, err
	}
	defer res.close()
	if res.StatusCode != http.StatusOK {
		return software.NVDDumpStats{}, res.rejected()
	}
	if err = markImporting(); err != nil {
		return software.NVDDumpStats{}, err
	}
	if err = s.DB.Metadata.Software.RestartSoftwareSource(ctx, "nvd"); err != nil {
		return software.NVDDumpStats{}, err
	}
	lastHistory := time.Now()
	var batchErr error
	stats, err := software.StreamNVDDump(res.ctx, res.body, expectedSHA256, 1000, func(batch []software.SourceEntry) error {
		if batchErr = s.DB.Metadata.Software.SaveSoftwareSourceBatch(ctx, gen, batch, int64(len(batch)), 0, false); batchErr != nil {
			return batchErr
		}
		h.run.Processed += int64(len(batch))
		if time.Since(lastHistory) >= 5*time.Second {
			h.checkpoint(ctx, "software_nvd_dump")
			lastHistory = time.Now()
		}
		return nil
	})
	switch {
	case err == nil:
		return stats, s.DB.Metadata.Software.SaveSoftwareSourceBatch(ctx, gen, nil, stats.InvalidProducts, stats.InvalidProducts, false)
	case batchErr != nil:
		return stats, batchErr
	case errors.Is(err, software.ErrNVDChecksumMismatch):
		return stats, &catalogError{message: "NIST NVD CPE archive integrity verification failed. Saved progress is preserved."}
	}
	return stats, res.readFailure(ctx)
}

func (s *softwareSync) syncSoftwareNVDIncremental(ctx context.Context, h *operationHistory, since, until time.Time, gen int64, apiKey string, warnings *store.SoftwareWarnings, markImporting func() error) (bool, error) {
	pace := s.softwareNVDPace(apiKey != "")
	startIndex := 0
	pages := 0
	total := 0
	invalid := 0
	var entries []software.SourceEntry
	startStr := since.UTC().Format("2006-01-02T15:04:05.000Z")
	endStr := until.UTC().Format("2006-01-02T15:04:05.000Z")

	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if pages > 0 {
			if err := outbound.Wait(ctx, pace); err != nil {
				return false, err
			}
		}
		if pages >= softwareMaxIncrementalPages {
			return false, errSoftwareIncrementalFallback
		}
		params := url.Values{
			"lastModStartDate": {startStr},
			"lastModEndDate":   {endStr},
			"resultsPerPage":   {strconv.Itoa(softwareNVDPageSize)},
			"startIndex":       {strconv.Itoa(startIndex)},
		}
		request := s.softwareRequest("software_nvd_incremental", "NIST NVD CPE API", s.softwareNVDAPIEndpoint()+"?"+params.Encode())
		// The API key must not follow a redirect to another host.
		request.redirect = nil
		if apiKey != "" {
			// Send the optional NVD API key exclusively in the apiKey header.
			request.header.Set("apiKey", apiKey)
		}
		res, err := s.openCatalog(ctx, h, request)
		if err != nil {
			return false, err
		}
		if res.StatusCode != http.StatusOK {
			res.close()
			if apiKey != "" && (res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden) {
				return false, &catalogError{message: "NIST NVD rejected the configured API key. Check the secret."}
			}
			// NVD also answers 404 to a key it does not know. The full archive keeps
			// the catalog current, but the administrator must hear about the key.
			warnings.KeyUnrecognized = apiKey != "" && res.StatusCode == http.StatusNotFound
			return false, errSoftwareIncrementalFallback
		}
		limited := &io.LimitedReader{R: res.body, N: (64 << 20) + 1}
		page, parseErr := software.ParseNVDAPIResponse(limited)
		res.close()
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if parseErr != nil || limited.N == 0 || page.StartIndex != startIndex || (pages > 0 && page.TotalResults != total) {
			return false, errSoftwareIncrementalFallback
		}
		total = page.TotalResults
		if total > software.MaxNVDIncrementalResults {
			return false, errSoftwareIncrementalFallback
		}
		// A deprecated CPE can be the last active version of a product. Only a
		// full snapshot can safely recompute the aggregated product and its versions.
		if page.UndatedDeprecations || (page.LatestDeprecation != nil && page.LatestDeprecation.After(since)) {
			return false, errSoftwareIncrementalFallback
		}
		entries = append(entries, page.Entries...)
		invalid += page.InvalidProducts
		pages++
		startIndex += page.ProductCount
		if startIndex == total {
			break
		}
	}
	if len(entries) == 0 {
		return false, nil
	}
	// Only stage incremental records after validating the whole window. A
	// full-export fallback must start without mutations from a rejected page walk.
	if err := markImporting(); err != nil {
		return false, err
	}
	for start := 0; start < len(entries); start += 1000 {
		batch := entries[start:min(start+1000, len(entries))]
		if err := s.DB.Metadata.Software.SaveSoftwareSourceBatch(ctx, gen, batch, int64(len(batch)), 0, true); err != nil {
			return false, err
		}
		h.run.Processed += int64(len(batch))
		h.checkpoint(ctx, "software_nvd_incremental")
	}
	return true, s.DB.Metadata.Software.SaveSoftwareSourceBatch(ctx, gen, nil, int64(invalid), int64(invalid), true)
}
