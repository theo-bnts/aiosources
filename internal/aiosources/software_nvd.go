package aiosources

import (
	"context"
	"errors"
	"fmt"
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

func (s *softwareSync) syncSoftwareNVD(ctx context.Context, h *operationHistory, state model.SoftwareStatus, gen int64, apiKey string, syncMeta *store.SoftwareSyncMeta, markImporting func() error) (bool, error) {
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
	canIncremental := state.NVDEntries > 0 &&
		state.NVDChangesThrough != nil &&
		!state.NeedsFullImport &&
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
		changed, err := s.syncSoftwareNVDIncremental(ctx, h, *state.NVDChangesThrough, now, gen, apiKey, markImporting)
		if err == nil {
			syncMeta.NVDChangesThrough = &now
			if meta.LastModifiedRaw != "" {
				syncMeta.NVDSnapshot = meta.LastModifiedRaw
			}
			if meta.SHA256 != "" {
				syncMeta.NVDSnapshotSHA256 = meta.SHA256
			}
			if meta.LastModifiedAt != nil {
				syncMeta.NVDSnapshotAt = meta.LastModifiedAt
			}
			if changed {
				h.run.Results["nvd_incremental"] = 1
			}
			return changed, nil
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
	syncMeta.NVDSnapshot = meta.LastModifiedRaw
	syncMeta.NVDSnapshotSHA256 = meta.SHA256
	if syncMeta.NVDSnapshotSHA256 == "" {
		syncMeta.NVDSnapshotSHA256 = stats.ContentSHA256
	}
	if syncMeta.NVDSnapshotSHA256 == "" {
		syncMeta.NVDSnapshotSHA256 = stats.TarSHA256
	}
	syncMeta.NVDSnapshotAt = meta.LastModifiedAt
	if stats.LatestModified != nil {
		syncMeta.NVDChangesThrough = stats.LatestModified
	} else if meta.LastModifiedAt != nil {
		syncMeta.NVDChangesThrough = meta.LastModifiedAt
	} else {
		syncMeta.NVDChangesThrough = &now
	}
	syncMeta.FullImport = true
	h.run.Results["full_import"] = 1
	return true, nil
}

func (s *softwareSync) fetchNVDMeta(ctx context.Context, h *operationHistory) (software.NVDMeta, error) {
	endpoint := s.softwareNVDMetaEndpoint()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return software.NVDMeta{}, outbound.ErrInvalidResponse
	}
	req.Header.Set("User-Agent", softwareAgent)
	client, err := s.prepareOutgoingClient(ctx, s.SoftwareHTTP, "metadata_seconds", false)
	if err != nil {
		return software.NVDMeta{}, err
	}
	if !s.softwareUsingCustomURLs() {
		client.CheckRedirect = trustedSoftwareExport
	}
	started := time.Now()
	res, err := client.Do(req)
	status := 0
	if res != nil {
		status = res.StatusCode
	}
	recordCatalogProviderCall(ctx, nil, h, "software_nvd_meta", status, started, err)
	if err != nil {
		if ctx.Err() != nil {
			return software.NVDMeta{}, ctx.Err()
		}
		return software.NVDMeta{}, &softwareError{message: "NIST NVD feed metadata could not be reached. Check network settings."}
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500 {
		wait := metadataRetryAfter(res.Header.Get("Retry-After"), 5*time.Minute, time.Now())
		return software.NVDMeta{}, &softwareError{message: "NIST NVD feed is temporarily unavailable. Saved progress is preserved.", retryAt: time.Now().Add(wait)}
	}
	if res.StatusCode != http.StatusOK {
		return software.NVDMeta{}, &softwareError{message: fmt.Sprintf("NIST NVD feed metadata returned HTTP %d.", res.StatusCode)}
	}
	meta, err := software.ParseNVDMeta(res.Body)
	if err != nil {
		if ctx.Err() != nil {
			return software.NVDMeta{}, ctx.Err()
		}
		return software.NVDMeta{}, &softwareError{message: "NIST NVD feed metadata could not be processed. Saved progress is preserved."}
	}
	return meta, nil
}

func (s *softwareSync) streamSoftwareNVDDump(ctx context.Context, h *operationHistory, expectedSHA256 string, gen int64, markImporting func() error) (software.NVDDumpStats, error) {
	endpoint := s.softwareNVDDumpEndpoint()
	client, err := s.prepareOutgoingClient(ctx, s.SoftwareHTTP, "inventory_seconds", false)
	if err != nil {
		return software.NVDDumpStats{}, err
	}
	headerTimeout := client.Timeout
	if headerTimeout <= 0 {
		headerTimeout = 2 * time.Minute
	}
	requestCtx, requestCancel := context.WithCancel(ctx)
	defer requestCancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return software.NVDDumpStats{}, outbound.ErrInvalidResponse
	}
	req.Header.Set("User-Agent", softwareAgent)
	streamClient := client
	streamClient.Timeout = 0
	if !s.softwareUsingCustomURLs() {
		streamClient.CheckRedirect = trustedSoftwareExport
	}
	idle := time.AfterFunc(headerTimeout, requestCancel)
	defer idle.Stop()

	started := time.Now()
	res, err := streamClient.Do(req)
	idle.Stop()
	status := 0
	if res != nil {
		status = res.StatusCode
	}
	recordCatalogProviderCall(ctx, requestCtx, h, "software_nvd_dump", status, started, err)
	if err != nil {
		if ctx.Err() != nil {
			return software.NVDDumpStats{}, ctx.Err()
		}
		if requestCtx.Err() != nil {
			return software.NVDDumpStats{}, &softwareError{message: "NIST NVD CPE archive timed out while connecting. Saved progress is preserved.", retryAt: time.Now().Add(5 * time.Minute)}
		}
		return software.NVDDumpStats{}, &softwareError{message: "NIST NVD CPE archive could not be reached. Check network settings."}
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500 {
		wait := metadataRetryAfter(res.Header.Get("Retry-After"), 5*time.Minute, time.Now())
		return software.NVDDumpStats{}, &softwareError{message: "NIST NVD CPE archive is temporarily unavailable. Saved progress is preserved.", retryAt: time.Now().Add(wait)}
	}
	if res.StatusCode != http.StatusOK {
		return software.NVDDumpStats{}, &softwareError{message: fmt.Sprintf("NIST NVD CPE archive returned HTTP %d.", res.StatusCode)}
	}
	if err = markImporting(); err != nil {
		return software.NVDDumpStats{}, err
	}
	body := &archiveReader{reader: res.Body, timer: idle}
	lastHistory := time.Now()
	var batchErr error
	stats, err := software.StreamNVDDump(requestCtx, body, expectedSHA256, 1000, func(batch []software.SourceEntry) error {
		if err := s.DB.Metadata.Software.SaveSoftwareSourceBatch(ctx, gen, batch, int64(len(batch)), 0, false); err != nil {
			batchErr = err
			return err
		}
		h.run.Processed += int64(len(batch))
		if time.Since(lastHistory) >= 5*time.Second {
			h.checkpoint(ctx, "software_nvd_dump")
			lastHistory = time.Now()
		}
		return nil
	})
	if err != nil {
		if ctx.Err() != nil {
			return stats, ctx.Err()
		}
		if batchErr != nil {
			return stats, batchErr
		}
		if requestCtx.Err() != nil {
			return stats, &softwareError{message: "NIST NVD CPE archive timed out while streaming. Saved progress is preserved.", retryAt: time.Now().Add(5 * time.Minute)}
		}
		if errors.Is(err, software.ErrNVDChecksumMismatch) {
			return stats, &softwareError{message: "NIST NVD CPE archive integrity verification failed. Saved progress is preserved.", retryAt: time.Now().Add(15 * time.Minute)}
		}
		return stats, &softwareError{message: "NIST NVD CPE archive could not be processed. Saved progress is preserved."}
	}
	return stats, nil
}

func (s *softwareSync) syncSoftwareNVDIncremental(ctx context.Context, h *operationHistory, since, until time.Time, gen int64, apiKey string, markImporting func() error) (bool, error) {
	pace := s.softwareNVDPace(apiKey != "")
	startIndex := 0
	pages := 0
	total := 0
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
		endpoint := s.softwareNVDAPIEndpoint() + "?" + params.Encode()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return false, outbound.ErrInvalidResponse
		}
		req.Header.Set("User-Agent", softwareAgent)
		if apiKey != "" {
			// Send the optional NVD API key exclusively in the apiKey header.
			req.Header.Set("apiKey", apiKey)
		}
		client, err := s.prepareOutgoingClient(ctx, s.SoftwareHTTP, "metadata_seconds", false)
		if err != nil {
			return false, err
		}
		started := time.Now()
		res, err := client.Do(req)
		status := 0
		if res != nil {
			status = res.StatusCode
		}
		recordCatalogProviderCall(ctx, nil, h, "software_nvd_incremental", status, started, err)
		if err != nil {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			return false, &softwareError{message: "NIST NVD CPE API could not be reached. Check network settings."}
		}
		if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
			drainAndClose(res.Body)
			if apiKey != "" {
				return false, &softwareError{message: "NIST NVD rejected the configured API key. Check the secret.", retryAt: time.Now().Add(15 * time.Minute)}
			}
			return false, errSoftwareIncrementalFallback
		}
		if res.StatusCode == http.StatusBadRequest || res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone {
			drainAndClose(res.Body)
			return false, errSoftwareIncrementalFallback
		}
		if res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500 {
			wait := metadataRetryAfter(res.Header.Get("Retry-After"), 5*time.Minute, time.Now())
			drainAndClose(res.Body)
			return false, &softwareError{message: "NIST NVD CPE API requested a waiting period. Saved progress is preserved.", retryAt: time.Now().Add(wait)}
		}
		if res.StatusCode != http.StatusOK {
			drainAndClose(res.Body)
			return false, errSoftwareIncrementalFallback
		}
		limited := &io.LimitedReader{R: res.Body, N: (64 << 20) + 1}
		page, parseErr := software.ParseNVDAPIResponse(limited)
		res.Body.Close()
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
	return true, nil
}
