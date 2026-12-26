package aiosources

import (
	"cmp"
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
)

func (s *softwareSync) syncSoftwareCaskFlowIcons(ctx context.Context, h *operationHistory, state model.SoftwareStatus, gen int64, markImporting func() error) (bool, error) {
	if err := s.DB.Metadata.Software.SetSoftwarePhase(ctx, "caskflow_icons"); err != nil {
		return false, err
	}
	h.checkpoint(ctx, "software_caskflow_icons")
	request := s.softwareRequest("software_caskflow_icons", "CaskFlow icon index", s.softwareCaskFlowIconsEndpoint())
	if state.CaskFlowIconsETag != "" {
		request.header.Set("If-None-Match", state.CaskFlowIconsETag)
	}
	res, err := s.openCatalog(ctx, h, request)
	if err != nil {
		return false, err
	}
	defer res.close()
	if res.StatusCode == http.StatusNotModified && state.CaskFlowIconsETag != "" {
		return false, nil
	}
	if res.StatusCode != http.StatusOK {
		return false, res.rejected()
	}
	icons, skipped, err := software.ParseCaskFlowIcons(res.body)
	if err != nil {
		return false, res.readFailure(ctx)
	}
	if err = markImporting(); err != nil {
		return false, err
	}
	if err = s.DB.Metadata.Software.SaveSoftwareProviderIcons(ctx, software.IconProviderCaskFlow, gen, icons, skipped); err != nil {
		return false, err
	}
	h.run.Processed += int64(len(icons))
	now := time.Now().UTC()
	return true, s.DB.Metadata.Software.SaveSoftwareCursors(ctx, store.SoftwareCursors{CaskFlowIconsETag: res.etag(), CaskFlowIconsSyncedAt: &now})
}

func (s *softwareSync) syncSoftwareWinGetIcons(ctx context.Context, h *operationHistory, state model.SoftwareStatus, gen int64, markImporting func() error) (bool, error) {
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
		if err = s.DB.Metadata.Software.SaveSoftwareIconBatch(ctx, software.IconProviderWinGet, gen, nil, 0, indexSkipped); err != nil {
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

	updated := anyIconChanged || state.WinGetIconsSyncedAt == nil
	if updated {
		if err = markImporting(); err != nil {
			return false, err
		}
	}
	now := time.Now().UTC()
	return updated, s.DB.Metadata.Software.SaveSoftwareCursors(ctx, store.SoftwareCursors{WinGetIconsETag: etag, WinGetIconsSyncedAt: &now})
}

func (s *softwareSync) downloadWinGetIconIndex(ctx context.Context, h *operationHistory, state model.SoftwareStatus) ([]software.WinGetIndexManifest, int64, string, bool, error) {
	request := s.softwareRequest("software_winget_icons", "Microsoft WinGet icon index", s.softwareWinGetIndexEndpoint())
	request.archive = true
	if state.WinGetIconsETag != "" {
		request.header.Set("If-None-Match", state.WinGetIconsETag)
	}
	res, err := s.openCatalog(ctx, h, request)
	if err != nil {
		return nil, 0, "", false, err
	}
	defer res.close()
	if res.StatusCode == http.StatusNotModified && state.WinGetIconsETag != "" {
		return nil, 0, "", true, nil
	}
	if res.StatusCode != http.StatusOK {
		return nil, 0, "", false, res.rejected()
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

	written, err := io.Copy(tmp, io.LimitReader(res.body, softwareWinGetMaxMSIXBytes+1))
	if err != nil {
		return nil, 0, "", false, res.readFailure(ctx)
	}
	if written > softwareWinGetMaxMSIXBytes {
		return nil, 0, "", false, &catalogError{message: "Microsoft WinGet icon index exceeds maximum supported size."}
	}

	manifests, skipped, err := software.ParseWinGetSourceMSIX(ctx, tmp, written)
	if err != nil {
		return nil, 0, "", false, res.readFailure(ctx)
	}
	return manifests, skipped, res.etag(), false, nil
}

type winGetManifestResult struct {
	entry       software.IconEntry
	hasEntry    bool
	skipped     bool
	iconChanged bool
}

type winGetManifestFailure struct {
	message string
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
	if redirect := s.softwareRedirect(); redirect != nil {
		client.CheckRedirect = redirect
	}
	policy, err := s.DB.Runtime.RuntimeValues(ctx, "metadata_retries")
	if err != nil {
		return false, err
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
				iconRef, skipped, failure := fetchWinGetManifestIcon(scanCtx, &client, policy, endpoint)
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
						// The icon of a new version is often published after its manifest.
						IconRef:    cmp.Or(iconRef, prev.IconRef),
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
		if err := s.DB.Metadata.Software.SaveSoftwareIconBatch(ctx, software.IconProviderWinGet, gen, batch, batchRead, batchSkipped); err != nil {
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
		return anyChanged, &catalogError{message: fatal.message}
	}
	return anyChanged, nil
}

func fetchWinGetManifestIcon(ctx context.Context, client *http.Client, policy map[string]int, endpoint string) (iconRef string, skipped bool, failure *winGetManifestFailure) {
	for attempt := 1; ; attempt++ {
		started := time.Now()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return "", true, nil
		}
		req.Header.Set("User-Agent", catalogAgent)
		failure = &winGetManifestFailure{started: started, message: "Microsoft WinGet manifests could not be reached. Saved progress is preserved."}
		res, err := client.Do(req)
		wait := time.Duration(policy["request_retry_seconds"]*(1<<(attempt-1))) * time.Second
		if err != nil {
			failure.cause = err
		} else {
			failure.status = res.StatusCode
			switch {
			case res.StatusCode == http.StatusOK:
				data, err := io.ReadAll(io.LimitReader(res.Body, softwareWinGetMaxManifestBytes+1))
				res.Body.Close()
				if err == nil {
					if len(data) > softwareWinGetMaxManifestBytes {
						return "", true, nil
					}
					return software.ParseWinGetManifestIcon(data), false, nil
				}
				failure.message, failure.cause = "Microsoft WinGet manifest stream was interrupted. Saved progress is preserved.", err
			case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
				drainAndClose(res.Body)
				return "", true, nil
			case res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= http.StatusInternalServerError:
				wait = metadataRetryAfter(res.Header.Get("Retry-After"), wait, time.Now())
				drainAndClose(res.Body)
				failure.message = "Microsoft WinGet manifest CDN is temporarily unavailable. Saved progress is preserved."
			default:
				drainAndClose(res.Body)
				failure.message = fmt.Sprintf("Microsoft WinGet manifest CDN returned HTTP %d. Saved progress is preserved.", res.StatusCode)
				return "", false, failure
			}
		}
		if ctx.Err() != nil {
			return "", false, nil
		}
		if attempt >= policy["request_attempts"] || wait > time.Minute {
			return "", false, failure
		}
		if outbound.Wait(ctx, wait) != nil {
			return "", false, nil
		}
	}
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
