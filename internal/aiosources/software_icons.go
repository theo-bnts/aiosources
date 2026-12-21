package aiosources

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/software"
	"github.com/theo-bnts/aiosources/internal/store"
)

const (
	softwareWinGetIconWorkers      = 16
	softwareWinGetIconBatchSize    = 250
	softwareWinGetMaxMSIXBytes     = 256 << 20 // 256 MiB archive guard
	softwareWinGetMaxManifestBytes = 2 << 20   // 2 MiB per compiled manifest YAML guard
	softwareWinGetRetryBackoff     = 250 * time.Millisecond
	softwareWinGetMaxRetryWait     = 2 * time.Second
)

func (s *softwareSync) syncSoftwareCaskFlowIcons(ctx context.Context, h *operationHistory, state model.SoftwareStatus, gen int64, syncMeta *store.SoftwareSyncMeta, markImporting func() error) (bool, error) {
	if err := s.DB.Metadata.Software.SetSoftwarePhase(ctx, "caskflow_icons"); err != nil {
		return false, err
	}
	h.checkpoint(ctx, "software_caskflow_icons")
	endpoint := s.softwareCaskFlowIconsEndpoint()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return false, outbound.ErrInvalidResponse
	}
	req.Header.Set("User-Agent", softwareAgent)
	if state.CaskFlowIconsSyncedAt != nil && state.CaskFlowIconsETag != "" && !state.NeedsFullImport {
		req.Header.Set("If-None-Match", state.CaskFlowIconsETag)
	}
	client, err := s.prepareOutgoingClient(ctx, s.SoftwareHTTP, "metadata_seconds", false)
	if err != nil {
		return false, err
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
	recordCatalogProviderCall(ctx, nil, h, "software_caskflow_icons", status, started, err)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, &softwareError{message: "CaskFlow icon index could not be reached. Check network settings."}
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotModified && req.Header.Get("If-None-Match") != "" {
		return false, nil
	}
	if res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500 {
		wait := metadataRetryAfter(res.Header.Get("Retry-After"), 5*time.Minute, time.Now())
		return false, &softwareError{message: "CaskFlow icon index is temporarily unavailable. Saved progress is preserved.", retryAt: time.Now().Add(wait)}
	}
	if res.StatusCode != http.StatusOK {
		return false, &softwareError{message: fmt.Sprintf("CaskFlow icon index returned HTTP %d.", res.StatusCode)}
	}
	icons, skipped, err := software.ParseCaskFlowIcons(res.Body)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, &softwareError{message: "CaskFlow icon index could not be processed. Saved progress is preserved."}
	}
	if err = markImporting(); err != nil {
		return false, err
	}
	if err = s.DB.Metadata.Software.SaveSoftwareProviderIcons(ctx, software.IconProviderCaskFlow, gen, icons, skipped); err != nil {
		return false, err
	}
	h.run.Processed += int64(len(icons))
	now := time.Now().UTC()
	syncMeta.CaskFlowIconsETag = strings.TrimSpace(res.Header.Get("ETag"))
	syncMeta.CaskFlowIconsSyncedAt = &now
	return true, nil
}

func (s *softwareSync) syncSoftwareWinGetIcons(ctx context.Context, h *operationHistory, state model.SoftwareStatus, gen int64, syncMeta *store.SoftwareSyncMeta, markImporting func() error) (bool, error) {
	if err := s.DB.Metadata.Software.SetSoftwarePhase(ctx, "winget_icons"); err != nil {
		return false, err
	}
	h.checkpoint(ctx, "software_winget_icons")

	manifests, indexSkipped, etag, notModified, err := s.downloadWinGetIconIndex(ctx, h, state)
	if err != nil || notModified {
		return false, err
	}

	existing, err := s.DB.Metadata.Software.LoadSoftwareIconHashes(ctx, software.IconProviderWinGet)
	if err != nil {
		return false, err
	}

	unchangedIDs := make([]string, 0, len(manifests))
	toFetch := make([]software.WinGetIndexManifest, 0, len(manifests))
	for _, m := range manifests {
		if prev, ok := existing[m.PackageID]; ok && prev.SourceHash == m.ManifestHash && m.ManifestHash != "" {
			unchangedIDs = append(unchangedIDs, m.PackageID)
			continue
		}
		toFetch = append(toFetch, m)
	}
	if len(unchangedIDs) > 0 {
		if err = s.DB.Metadata.Software.TouchSoftwareIcons(ctx, software.IconProviderWinGet, gen, unchangedIDs); err != nil {
			return false, err
		}
	}

	anyIconChanged := false
	if len(toFetch) > 0 {
		changed, err := s.scanWinGetManifestIcons(ctx, h, gen, toFetch, existing, indexSkipped, markImporting)
		if err != nil {
			return false, err
		}
		anyIconChanged = changed
		indexSkipped = 0
	} else if indexSkipped > 0 {
		if err = s.DB.Metadata.Software.SaveSoftwareIconBatch(ctx, gen, nil, 0, indexSkipped); err != nil {
			return false, err
		}
	}

	prunedWithIcon, err := s.DB.Metadata.Software.PruneSoftwareProviderIcons(ctx, software.IconProviderWinGet, gen)
	if err != nil {
		return false, err
	}
	if prunedWithIcon > 0 {
		anyIconChanged = true
	}

	now := time.Now().UTC()
	syncMeta.WinGetIconsETag = etag
	syncMeta.WinGetIconsSyncedAt = &now

	updated := anyIconChanged || state.WinGetIconsSyncedAt == nil
	if updated {
		if err = markImporting(); err != nil {
			return false, err
		}
	}
	return updated, nil
}

func (s *softwareSync) downloadWinGetIconIndex(ctx context.Context, h *operationHistory, state model.SoftwareStatus) ([]software.WinGetIndexManifest, int64, string, bool, error) {
	client, err := s.prepareOutgoingClient(ctx, s.SoftwareHTTP, "inventory_seconds", false)
	if err != nil {
		return nil, 0, "", false, err
	}
	headerTimeout := client.Timeout
	if headerTimeout <= 0 {
		headerTimeout = 2 * time.Minute
	}
	requestCtx, requestCancel := context.WithCancel(ctx)
	defer requestCancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, s.softwareWinGetIndexEndpoint(), nil)
	if err != nil {
		return nil, 0, "", false, outbound.ErrInvalidResponse
	}
	req.Header.Set("User-Agent", softwareAgent)
	if state.WinGetIconsSyncedAt != nil && state.WinGetIconsETag != "" && !state.NeedsFullImport {
		req.Header.Set("If-None-Match", state.WinGetIconsETag)
	}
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
	recordCatalogProviderCall(ctx, requestCtx, h, "software_winget_icons", status, started, err)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, "", false, ctx.Err()
		}
		if requestCtx.Err() != nil {
			return nil, 0, "", false, &softwareError{message: "Microsoft WinGet icon index timed out while connecting. Saved progress is preserved.", retryAt: time.Now().Add(5 * time.Minute)}
		}
		return nil, 0, "", false, &softwareError{message: "Microsoft WinGet icon index could not be reached. Check network settings."}
	}
	if res.StatusCode != http.StatusOK {
		defer drainAndClose(res.Body)
	} else {
		defer res.Body.Close()
	}
	if res.StatusCode == http.StatusNotModified && req.Header.Get("If-None-Match") != "" {
		return nil, 0, "", true, nil
	}
	if res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500 {
		wait := metadataRetryAfter(res.Header.Get("Retry-After"), 5*time.Minute, time.Now())
		return nil, 0, "", false, &softwareError{message: "Microsoft WinGet icon index is temporarily unavailable. Saved progress is preserved.", retryAt: time.Now().Add(wait)}
	}
	if res.StatusCode != http.StatusOK {
		return nil, 0, "", false, &softwareError{message: fmt.Sprintf("Microsoft WinGet icon index returned HTTP %d.", res.StatusCode)}
	}

	tmp, err := os.CreateTemp("", "aiosources-winget-source-*.msix")
	if err != nil {
		return nil, 0, "", false, err
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}()

	body := &archiveReader{reader: res.Body, timer: idle}
	written, err := io.Copy(tmp, io.LimitReader(body, softwareWinGetMaxMSIXBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, "", false, ctx.Err()
		}
		if requestCtx.Err() != nil {
			return nil, 0, "", false, &softwareError{message: "Microsoft WinGet icon index timed out while downloading. Saved progress is preserved.", retryAt: time.Now().Add(5 * time.Minute)}
		}
		return nil, 0, "", false, &softwareError{message: "Microsoft WinGet icon index could not be downloaded. Saved progress is preserved."}
	}
	if written > softwareWinGetMaxMSIXBytes {
		return nil, 0, "", false, &softwareError{message: "Microsoft WinGet icon index exceeds maximum supported size."}
	}

	manifests, skipped, err := software.ParseWinGetSourceMSIX(ctx, tmp, written)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, "", false, ctx.Err()
		}
		return nil, 0, "", false, &softwareError{message: "Microsoft WinGet icon index could not be processed. Saved progress is preserved."}
	}
	return manifests, skipped, strings.TrimSpace(res.Header.Get("ETag")), false, nil
}

type winGetManifestResult struct {
	entry       software.IconEntry
	hasEntry    bool
	skipped     bool
	iconChanged bool
}

type winGetManifestFailure struct {
	err     *softwareError
	status  int
	started time.Time
	cause   error
}

func (s *softwareSync) scanWinGetManifestIcons(
	ctx context.Context,
	h *operationHistory,
	gen int64,
	toFetch []software.WinGetIndexManifest,
	existing map[string]store.StoredSoftwareIcon,
	initialSkipped int64,
	markImporting func() error,
) (bool, error) {
	baseURL, err := url.Parse(s.softwareWinGetCacheBaseEndpoint())
	if err != nil || baseURL.Scheme == "" || baseURL.Host == "" {
		return false, outbound.ErrInvalidResponse
	}
	client, err := s.prepareOutgoingClient(ctx, s.SoftwareHTTP, "metadata_seconds", false)
	if err != nil {
		return false, err
	}
	if client.Timeout <= 0 {
		client.Timeout = 15 * time.Second
	}
	if !s.softwareUsingCustomURLs() {
		client.CheckRedirect = trustedSoftwareExport
	}

	scanCtx, scanCancel := context.WithCancel(ctx)
	defer scanCancel()

	workerCount := min(softwareWinGetIconWorkers, len(toFetch))
	jobs := make(chan software.WinGetIndexManifest, workerCount*2)
	results := make(chan winGetManifestResult, workerCount*2)

	var failOnce sync.Once
	var fatal *winGetManifestFailure
	recordFatal := func(f winGetManifestFailure) {
		failOnce.Do(func() {
			fatal = &f
			scanCancel()
		})
	}

	var wg sync.WaitGroup
	for range workerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for m := range jobs {
				if scanCtx.Err() != nil {
					return
				}
				endpoint, ok := buildWinGetManifestURL(baseURL, m.ManifestPath)
				if !ok {
					select {
					case results <- winGetManifestResult{skipped: true}:
					case <-scanCtx.Done():
					}
					continue
				}
				iconRef, skipped, failure := fetchWinGetManifestIcon(scanCtx, &client, endpoint)
				if failure != nil {
					if scanCtx.Err() == nil {
						recordFatal(*failure)
					}
					return
				}
				prev, hadPrev := existing[m.PackageID]
				if skipped {
					res := winGetManifestResult{skipped: true}
					if hadPrev {
						// Preserve the prior icon and old SourceHash so pruning retains it
						// and the next sync retries this manifest version.
						res.entry = software.IconEntry{
							Provider:   software.IconProviderWinGet,
							ExternalID: m.PackageID,
							IconRef:    prev.IconRef,
							SourceHash: prev.SourceHash,
						}
						res.hasEntry = true
					}
					select {
					case results <- res:
					case <-scanCtx.Done():
					}
					continue
				}
				res := winGetManifestResult{
					entry: software.IconEntry{
						Provider:   software.IconProviderWinGet,
						ExternalID: m.PackageID,
						IconRef:    iconRef,
						SourceHash: m.ManifestHash,
					},
					hasEntry:    true,
					iconChanged: iconRef != "" && iconRef != prev.IconRef,
				}
				select {
				case results <- res:
				case <-scanCtx.Done():
					return
				}
			}
		}()
	}

	go func() {
		defer close(jobs)
		for _, m := range toFetch {
			select {
			case jobs <- m:
			case <-scanCtx.Done():
				return
			}
		}
	}()

	go func() {
		wg.Wait()
		close(results)
	}()

	batch := make([]software.IconEntry, 0, softwareWinGetIconBatchSize)
	var batchRead int64
	batchSkipped := initialSkipped
	batchChanged := false
	anyChanged := false
	lastHistory := time.Now()

	flush := func() error {
		if len(batch) == 0 && batchRead == 0 && batchSkipped == 0 {
			return nil
		}
		if batchChanged {
			if err := markImporting(); err != nil {
				return err
			}
			anyChanged = true
		}
		if err := s.DB.Metadata.Software.SaveSoftwareIconBatch(ctx, gen, batch, batchRead, batchSkipped); err != nil {
			return err
		}
		h.run.Processed += batchRead
		batch = batch[:0]
		batchRead = 0
		batchSkipped = 0
		batchChanged = false
		if time.Since(lastHistory) >= 5*time.Second {
			h.checkpoint(ctx, "software_winget_icons")
			lastHistory = time.Now()
		}
		return nil
	}

	var saveErr error
	for res := range results {
		if saveErr != nil {
			continue
		}
		batchRead++
		if res.skipped {
			batchSkipped++
		}
		if res.hasEntry {
			batch = append(batch, res.entry)
			if res.iconChanged {
				batchChanged = true
			}
		}
		if len(batch) >= softwareWinGetIconBatchSize || batchRead >= softwareWinGetIconBatchSize {
			if err := flush(); err != nil {
				saveErr = err
				scanCancel()
			}
		}
	}
	if saveErr != nil {
		return anyChanged, saveErr
	}
	if ctx.Err() == nil {
		if err := flush(); err != nil {
			return anyChanged, err
		}
	}
	if ctx.Err() != nil {
		return anyChanged, ctx.Err()
	}
	if fatal != nil {
		recordCatalogProviderCall(ctx, nil, h, "software_winget_icons", fatal.status, fatal.started, fatal.cause)
		return anyChanged, fatal.err
	}
	return anyChanged, nil
}

func fetchWinGetManifestIcon(ctx context.Context, client *http.Client, endpoint string) (iconRef string, skipped bool, failure *winGetManifestFailure) {
	for attempt := 0; attempt < 2; attempt++ {
		started := time.Now()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return "", true, nil
		}
		req.Header.Set("User-Agent", softwareAgent)
		res, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return "", false, nil
			}
			if attempt == 0 {
				if outbound.Wait(ctx, softwareWinGetRetryBackoff) != nil {
					return "", false, nil
				}
				continue
			}
			return "", false, &winGetManifestFailure{
				err:     &softwareError{message: "Microsoft WinGet manifests could not be reached. Saved progress is preserved.", retryAt: time.Now().Add(5 * time.Minute)},
				started: started,
				cause:   err,
			}
		}
		status := res.StatusCode
		if status == http.StatusNotFound || status == http.StatusGone {
			drainAndClose(res.Body)
			return "", true, nil
		}
		if status == http.StatusTooManyRequests || status >= 500 {
			retryAfterHeader := res.Header.Get("Retry-After")
			drainAndClose(res.Body)
			if attempt == 0 {
				wait := min(metadataRetryAfter(retryAfterHeader, softwareWinGetRetryBackoff, time.Now()), softwareWinGetMaxRetryWait)
				if outbound.Wait(ctx, wait) != nil {
					return "", false, nil
				}
				continue
			}
			wait := metadataRetryAfter(retryAfterHeader, 5*time.Minute, time.Now())
			return "", false, &winGetManifestFailure{
				err:     &softwareError{message: "Microsoft WinGet manifest CDN is temporarily unavailable. Saved progress is preserved.", retryAt: time.Now().Add(wait)},
				status:  status,
				started: started,
			}
		}
		if status != http.StatusOK {
			drainAndClose(res.Body)
			return "", false, &winGetManifestFailure{
				err:     &softwareError{message: fmt.Sprintf("Microsoft WinGet manifest CDN returned HTTP %d. Saved progress is preserved.", status)},
				status:  status,
				started: started,
			}
		}
		data, readErr := io.ReadAll(io.LimitReader(res.Body, softwareWinGetMaxManifestBytes+1))
		res.Body.Close()
		if readErr != nil {
			if ctx.Err() != nil {
				return "", false, nil
			}
			if attempt == 0 {
				if outbound.Wait(ctx, softwareWinGetRetryBackoff) != nil {
					return "", false, nil
				}
				continue
			}
			return "", false, &winGetManifestFailure{
				err:     &softwareError{message: "Microsoft WinGet manifest stream was interrupted. Saved progress is preserved.", retryAt: time.Now().Add(5 * time.Minute)},
				status:  status,
				started: started,
				cause:   readErr,
			}
		}
		if len(data) > softwareWinGetMaxManifestBytes {
			return "", true, nil
		}
		return software.ParseWinGetManifestIcon(data), false, nil
	}
	return "", true, nil
}

func buildWinGetManifestURL(base *url.URL, manifestPath string) (string, bool) {
	segments, ok := software.ValidWinGetManifestPath(manifestPath)
	if !ok || base == nil || base.Scheme == "" || base.Host == "" {
		return "", false
	}
	escaped := make([]string, len(segments))
	for i, seg := range segments {
		escaped[i] = url.PathEscape(seg)
	}
	prefix := strings.TrimRight(base.Path, "/")
	rawPrefix := strings.TrimRight(base.EscapedPath(), "/")
	u := *base
	u.RawQuery = ""
	u.Fragment = ""
	u.Path = prefix + "/" + strings.Join(segments, "/")
	u.RawPath = rawPrefix + "/" + strings.Join(escaped, "/")
	if u.Scheme != base.Scheme || u.Host != base.Host {
		return "", false
	}
	return u.String(), true
}
