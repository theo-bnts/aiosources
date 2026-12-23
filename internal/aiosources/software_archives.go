package aiosources

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/software"
	"github.com/theo-bnts/aiosources/internal/store"
)

type softwareArchiveSync struct {
	source   string
	callKind string
	endpoint string
	etag     string
	label    string
	stream   func(context.Context, io.Reader, int, func([]software.SourceEntry) error) (invalid int64, err error)
	cursors  func(etag string, at *time.Time) store.SoftwareCursors
}

func (s *softwareSync) syncSoftwareArchive(ctx context.Context, h *operationHistory, gen int64, spec softwareArchiveSync, markImporting func() error) (bool, error) {
	if err := s.DB.Metadata.Software.SetSoftwarePhase(ctx, spec.source); err != nil {
		return false, err
	}
	h.checkpoint(ctx, spec.callKind)
	request := s.softwareRequest(spec.callKind, spec.label, spec.endpoint)
	request.archive = true
	if spec.etag != "" {
		request.header.Set("If-None-Match", spec.etag)
	}
	res, err := s.openCatalog(ctx, h, request)
	if err != nil {
		return false, err
	}
	defer res.close()
	if res.StatusCode == http.StatusNotModified && spec.etag != "" {
		return false, nil
	}
	if res.StatusCode != http.StatusOK {
		return false, res.rejected()
	}
	if err = markImporting(); err != nil {
		return false, err
	}
	if err = s.DB.Metadata.Software.RestartSoftwareSource(ctx, spec.source); err != nil {
		return false, err
	}
	lastHistory := time.Now()
	var batchErr error
	invalid, err := spec.stream(res.ctx, res.body, 500, func(batch []software.SourceEntry) error {
		if batchErr = s.DB.Metadata.Software.SaveSoftwareSourceBatch(ctx, gen, batch, int64(len(batch)), 0, false); batchErr != nil {
			return batchErr
		}
		h.run.Processed += int64(len(batch))
		if time.Since(lastHistory) >= 5*time.Second {
			h.checkpoint(ctx, spec.callKind)
			lastHistory = time.Now()
		}
		return nil
	})
	if err != nil {
		if batchErr != nil {
			return false, batchErr
		}
		return false, res.readFailure(ctx)
	}
	if err = s.DB.Metadata.Software.SaveSoftwareSourceBatch(ctx, gen, nil, invalid, invalid, false); err != nil {
		return false, err
	}
	if err = s.DB.Metadata.Software.PruneSoftwareSourceEntries(ctx, spec.source, gen); err != nil {
		return false, err
	}
	now := time.Now().UTC()
	return true, s.DB.Metadata.Software.SaveSoftwareCursors(ctx, spec.cursors(res.etag(), &now))
}

func (s *softwareSync) syncSoftwareWinGet(ctx context.Context, h *operationHistory, state model.SoftwareStatus, gen int64, markImporting func() error) (bool, error) {
	return s.syncSoftwareArchive(ctx, h, gen, softwareArchiveSync{
		source:   "winget",
		callKind: "software_winget",
		endpoint: s.softwareWinGetEndpoint(),
		etag:     state.WinGetETag,
		label:    "Microsoft WinGet archive",
		stream: func(ctx context.Context, r io.Reader, batchSize int, emit func([]software.SourceEntry) error) (int64, error) {
			stats, err := software.StreamWinGetArchive(ctx, r, batchSize, emit)
			return stats.InvalidManifests, err
		},
		cursors: func(etag string, at *time.Time) store.SoftwareCursors {
			return store.SoftwareCursors{WinGetETag: etag, WinGetSyncedAt: at}
		},
	}, markImporting)
}

func (s *softwareSync) syncSoftwareHomebrew(ctx context.Context, h *operationHistory, state model.SoftwareStatus, gen int64, markImporting func() error) (bool, error) {
	return s.syncSoftwareArchive(ctx, h, gen, softwareArchiveSync{
		source:   "homebrew",
		callKind: "software_homebrew",
		endpoint: s.softwareHomebrewEndpoint(),
		etag:     state.HomebrewETag,
		label:    "Homebrew Cask catalog",
		stream: func(ctx context.Context, r io.Reader, batchSize int, emit func([]software.SourceEntry) error) (int64, error) {
			stats, err := software.StreamHomebrewCasks(ctx, r, batchSize, emit)
			return stats.InvalidCasks, err
		},
		cursors: func(etag string, at *time.Time) store.SoftwareCursors {
			return store.SoftwareCursors{HomebrewETag: etag, HomebrewSyncedAt: at}
		},
	}, markImporting)
}
