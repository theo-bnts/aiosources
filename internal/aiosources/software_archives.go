package aiosources

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/software"
	"github.com/theo-bnts/aiosources/internal/store"
)

type softwareArchiveSync struct {
	phase        string
	callKind     string
	endpoint     string
	etag         string
	hasEntries   bool
	connectLabel string
	statusLabel  string
	stream       func(context.Context, io.Reader, int, func([]software.SourceEntry) error) error
	recordSync   func(etag string, at *time.Time)
}

func (s *softwareSync) syncSoftwareArchive(ctx context.Context, h *operationHistory, state model.SoftwareStatus, gen int64, spec softwareArchiveSync, markImporting func() error) (bool, error) {
	if err := s.DB.Metadata.Software.SetSoftwarePhase(ctx, spec.phase); err != nil {
		return false, err
	}
	h.checkpoint(ctx, spec.callKind)
	client, err := s.prepareOutgoingClient(ctx, s.SoftwareHTTP, "inventory_seconds", false)
	if err != nil {
		return false, err
	}
	headerTimeout := client.Timeout
	if headerTimeout <= 0 {
		headerTimeout = 2 * time.Minute
	}
	requestCtx, requestCancel := context.WithCancel(ctx)
	defer requestCancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, spec.endpoint, nil)
	if err != nil {
		return false, outbound.ErrInvalidResponse
	}
	req.Header.Set("User-Agent", softwareAgent)
	if spec.hasEntries && spec.etag != "" && !state.NeedsFullImport {
		req.Header.Set("If-None-Match", spec.etag)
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
	recordCatalogProviderCall(ctx, requestCtx, h, spec.callKind, status, started, err)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if requestCtx.Err() != nil {
			return false, &softwareError{message: spec.connectLabel + " timed out while connecting. Saved progress is preserved.", retryAt: time.Now().Add(5 * time.Minute)}
		}
		return false, &softwareError{message: spec.connectLabel + " could not be reached. Check network settings."}
	}
	if res.StatusCode != http.StatusOK {
		defer drainAndClose(res.Body)
	} else {
		defer res.Body.Close()
	}
	if res.StatusCode == http.StatusNotModified && req.Header.Get("If-None-Match") != "" {
		return false, nil
	}
	if res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500 {
		wait := metadataRetryAfter(res.Header.Get("Retry-After"), 5*time.Minute, time.Now())
		return false, &softwareError{message: spec.statusLabel + " is temporarily unavailable. Saved progress is preserved.", retryAt: time.Now().Add(wait)}
	}
	if res.StatusCode != http.StatusOK {
		return false, &softwareError{message: fmt.Sprintf("%s returned HTTP %d.", spec.statusLabel, res.StatusCode)}
	}
	if err = markImporting(); err != nil {
		return false, err
	}
	body := &archiveReader{reader: res.Body, timer: idle}
	lastHistory := time.Now()
	var batchErr error
	if err = spec.stream(requestCtx, body, 500, func(batch []software.SourceEntry) error {
		if err := s.DB.Metadata.Software.SaveSoftwareSourceBatch(ctx, gen, batch, int64(len(batch)), 0, false); err != nil {
			batchErr = err
			return err
		}
		h.run.Processed += int64(len(batch))
		if time.Since(lastHistory) >= 5*time.Second {
			h.checkpoint(ctx, spec.callKind)
			lastHistory = time.Now()
		}
		return nil
	}); err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if batchErr != nil {
			return false, batchErr
		}
		if requestCtx.Err() != nil {
			return false, &softwareError{message: spec.statusLabel + " timed out while streaming. Saved progress is preserved.", retryAt: time.Now().Add(5 * time.Minute)}
		}
		return false, &softwareError{message: spec.statusLabel + " could not be processed. Saved progress is preserved."}
	}
	if err = s.DB.Metadata.Software.PruneSoftwareSourceEntries(ctx, spec.phase, gen); err != nil {
		return false, err
	}
	now := time.Now().UTC()
	spec.recordSync(strings.TrimSpace(res.Header.Get("ETag")), &now)
	return true, nil
}

func (s *softwareSync) syncSoftwareWinGet(ctx context.Context, h *operationHistory, state model.SoftwareStatus, gen int64, syncMeta *store.SoftwareSyncMeta, markImporting func() error) (bool, error) {
	return s.syncSoftwareArchive(ctx, h, state, gen, softwareArchiveSync{
		phase:        "winget",
		callKind:     "software_winget",
		endpoint:     s.softwareWinGetEndpoint(),
		etag:         state.WinGetETag,
		hasEntries:   state.WinGetEntries > 0,
		connectLabel: "Microsoft WinGet repository archive",
		statusLabel:  "Microsoft WinGet archive",
		stream: func(ctx context.Context, r io.Reader, batchSize int, emit func([]software.SourceEntry) error) error {
			_, err := software.StreamWinGetArchive(ctx, r, batchSize, emit)
			return err
		},
		recordSync: func(etag string, at *time.Time) {
			syncMeta.WinGetETag = etag
			syncMeta.WinGetSyncedAt = at
		},
	}, markImporting)
}

func (s *softwareSync) syncSoftwareHomebrew(ctx context.Context, h *operationHistory, state model.SoftwareStatus, gen int64, syncMeta *store.SoftwareSyncMeta, markImporting func() error) (bool, error) {
	return s.syncSoftwareArchive(ctx, h, state, gen, softwareArchiveSync{
		phase:        "homebrew",
		callKind:     "software_homebrew",
		endpoint:     s.softwareHomebrewEndpoint(),
		etag:         state.HomebrewETag,
		hasEntries:   state.HomebrewEntries > 0,
		connectLabel: "Homebrew Cask catalog",
		statusLabel:  "Homebrew Cask catalog",
		stream: func(ctx context.Context, r io.Reader, batchSize int, emit func([]software.SourceEntry) error) error {
			_, err := software.StreamHomebrewCasks(ctx, r, batchSize, emit)
			return err
		},
		recordSync: func(etag string, at *time.Time) {
			syncMeta.HomebrewETag = etag
			syncMeta.HomebrewSyncedAt = at
		},
	}, markImporting)
}
