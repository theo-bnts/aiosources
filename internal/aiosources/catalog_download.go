package aiosources

import (
	"context"
	"errors"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/release"
	"github.com/theo-bnts/aiosources/internal/store"
)

// A download is an explicit administrator action. Readiness checks use the
// providers' cached-only safeguards and never start a new uncached download.
func (s *catalogService) CatalogDownload(ctx context.Context, workID int64, input model.CatalogDownloadInput) (model.CatalogDownload, error) {
	if input.DownloadToken != "" {
		return model.CatalogDownload{}, model.ErrInvalid
	}
	return s.catalogDownload(ctx, workID, input, "", "", nil)
}

func (s *catalogService) catalogDownload(ctx context.Context, workID int64, input model.CatalogDownloadInput, operationID, expectedAccount string, visitor *PublicInstallation) (result model.CatalogDownload, downloadErr error) {
	if !model.IsDebridService(input.Service) || !store.ValidOccurrenceID(input.OccurrenceID) || input.Fingerprint == "" || len(input.Fingerprint) > 128 {
		return result, model.ErrInvalid
	}
	if input.PreparationID != "" {
		id, err := strconv.ParseInt(input.PreparationID, 10, 64)
		if input.AllowUncached || ((input.Service == "alldebrid" || input.Service == "torbox") && (err != nil || id < 0 || (input.Service == "alldebrid" && id == 0) || strconv.FormatInt(id, 10) != input.PreparationID)) || len(input.PreparationID) > 1024 {
			return result, model.ErrInvalid
		}
	}
	if err := s.acquireCapacity(ctx, &s.downloadSlots, "download_jobs", false); err != nil {
		return result, err
	}
	defer s.downloadSlots.release()
	title, r, id, rows, err := s.catalogDownloadContext(ctx, workID, input)
	if err != nil {
		return result, err
	}
	var selected *store.CatalogRecord
	for i := range rows {
		if rows[i].OccurrenceID == input.OccurrenceID {
			selected = &rows[i]
			break
		}
	}
	if selected == nil || !model.ValidInfoHash(selected.Hash) || !release.MatchesEpisode(selected.AIORecord, release.Parse(selected.Title), r) {
		return result, model.ErrNotFound
	}
	if input.Fingerprint != selected.Fingerprint {
		return result, model.ErrConflict
	}
	lock := "catalog-download:" + input.Service + ":" + selected.OccurrenceID
	trigger := "manual"
	if visitor != nil {
		feature := "browse"
		if workID == 0 {
			feature = "search"
		}
		if _, err = s.PublicCatalogAccess(ctx, visitor, feature); err != nil {
			return result, err
		}
		if visitor.Services[input.Service] == "" || !AllowsInstallation(visitor.Preferences, selected.Provider, input.Service, r.Type) {
			return result, outbound.ErrAuth
		}
		lock = "public-" + lock + ":" + fingerprint(visitor.Services[input.Service])
		trigger = "public"
	}
	unlock, locked, err := s.DB.AIOLock(ctx, lock)
	if err != nil {
		return result, err
	}
	if !locked {
		return result, model.ErrBusy
	}
	defer unlock()
	var h *operationHistory
	if operationID != "" {
		run, e := s.DB.Operations.ResumeDownloadOperation(ctx, operationID)
		err = e
		h = &operationHistory{service: s.serviceRuntime, run: run}
	} else {
		h, err = s.beginOperation(ctx, "download", input.Service, trigger, r.Type+":"+id, lock)
	}
	if err != nil {
		return result, err
	}
	result.OperationID = h.run.ID
	result.Service = input.Service
	defer func() {
		if errors.Is(downloadErr, debrid.ErrPending) {
			h.run.Processed = 1
			h.run.Phase = "waiting"
			h.finish(ctx, nil)
		} else {
			h.finish(ctx, downloadErr)
		}
	}()
	config, err := s.DB.AIOConfigCached(ctx)
	if err != nil {
		return result, err
	}
	var key string
	if visitor != nil {
		key = visitor.Services[input.Service]
	} else {
		secret := config.DebridSecret(input.Service)
		key, err = s.key(ctx, secret)
		if err != nil {
			return result, err
		}
	}
	if expectedAccount != "" && fingerprint(key) != expectedAccount {
		return result, model.ErrConflict
	}
	continuation := model.OperationDownload{WorkID: workID, Input: input, Account: fingerprint(key)}
	if visitor == nil {
		if err = s.DB.Operations.SaveOperationDownload(ctx, result.OperationID, continuation); err != nil {
			return result, err
		}
	}
	h.checkpoint(ctx, "download")
	var archive debrid.Archive
	policy := playbackPolicy{SelectionFile: input.File, AllFiles: input.AllFiles, CachedOnly: !input.AllowUncached, Fingerprint: input.Fingerprint, Account: fingerprint(key), PreparationID: input.PreparationID, PreparedID: &result.PreparationID, Archive: &archive}
	if workID == 0 {
		policy.RawOccurrence = selected.OccurrenceID
	}
	if visitor != nil {
		policy.Preferences = &visitor.Preferences
	}
	var knownFiles []model.AIOFile
	if debrid.IsMultiFileResource(title.Type) && input.PreparationID == "" && !input.AllowUncached {
		observed, e := s.DB.Availability.SharedAvailability(ctx, input.Service, []string{selected.Hash}, time.Now().Add(-time.Duration(config.CacheMinutes)*time.Minute))
		if e != nil {
			return result, e
		}
		if len(observed) == 1 && observed[0].Cached {
			knownFiles = release.DownloadFiles(observed[0].Files, r)
			if input.File == "" && !input.AllFiles && len(knownFiles) > 1 {
				result.Files = knownFiles
				result.Status = "pending"
				return result, debrid.ErrPending
			}
			if input.AllFiles && input.Service != "torbox" && len(knownFiles) > model.MaxCatalogArchiveFiles {
				return result, debrid.ErrArchiveTooManyFiles
			}
		}
	}
	result.URL, downloadErr = s.player.playbackWithPolicy(debrid.WithRecorder(ctx, h), input.Service, selected.Provider, selected.SourceID, r.Type, id, visitor, policy)
	if visitor == nil && result.PreparationID != "" {
		continuation.Input.PreparationID = result.PreparationID
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		err = s.DB.Operations.SaveOperationDownload(saveCtx, result.OperationID, continuation)
		cancel()
		if err != nil {
			return result, err
		}
	}
	result.Status = "ready"
	if errors.Is(downloadErr, debrid.ErrPending) {
		result.Status = "pending"
		var choice *debrid.FileChoice
		if errors.As(downloadErr, &choice) {
			result.Files = choice.Files
		}
		return result, downloadErr
	}
	if downloadErr == nil {
		h.run.Processed = 1
		h.run.Phase = "ready"
		result.MediaType = model.NormalizeVirusTotalCategory(title.Type)
		result.Account = fingerprint(key)
		if archive.Native || len(archive.Entries) > 0 {
			result.Archive = true
			result.FileCount = archive.FileCount
			result.Size = archive.TotalSize
			result.Filename = ArchiveFilename(selected.Title)
			result.ReleaseKey = strings.ToLower(selected.Hash) + ":archive"
			result.ArchiveEntries = archive.Entries
			result.PreparationID = ""
			return result, nil
		}
		chosenPath := input.File
		if chosenPath != "" {
			for _, f := range knownFiles {
				if f.Path == chosenPath && f.Size > 0 {
					result.Size = f.Size
					break
				}
			}
			result.Filename = path.Base(strings.ReplaceAll(chosenPath, "\\", "/"))
		} else if len(knownFiles) == 1 {
			chosenPath = knownFiles[0].Path
			result.Filename = path.Base(strings.ReplaceAll(knownFiles[0].Path, "\\", "/"))
			if knownFiles[0].Size > 0 {
				result.Size = knownFiles[0].Size
			}
		}
		if result.Filename == "" || result.Filename == "." || result.Filename == "/" {
			if parsed, pErr := url.Parse(result.URL); pErr == nil {
				base := path.Base(parsed.Path)
				if decoded, dErr := url.PathUnescape(base); dErr == nil && decoded != "" {
					base = decoded
				}
				if base != "" && base != "." && base != "/" {
					result.Filename = base
				}
			}
		}
		if result.Filename == "" {
			result.Filename = selected.Title
		}
		hasEpisode := (r.Season != nil && *r.Season > 0) || (r.Episode != nil && *r.Episode > 0)
		if result.Size == 0 && len(knownFiles) == 0 && selected.Size > 0 && !hasEpisode {
			result.Size = selected.Size
		}
		if chosenPath != "" {
			result.ReleaseKey = strings.ToLower(selected.Hash) + ":" + path.Clean(strings.ReplaceAll(chosenPath, "\\", "/"))
		} else if hasEpisode {
			seasonNum, episodeNum := 0, 0
			if r.Season != nil {
				seasonNum = *r.Season
			}
			if r.Episode != nil {
				episodeNum = *r.Episode
			}
			result.ReleaseKey = strings.ToLower(selected.Hash) + ":s" + strconv.Itoa(seasonNum) + "e" + strconv.Itoa(episodeNum) + ":" + result.Filename
		} else {
			result.ReleaseKey = strings.ToLower(selected.Hash) + ":" + result.Filename
		}
	}
	result.PreparationID = ""
	return result, downloadErr
}

func (s *catalogService) retireUnavailableOperationDownload(ctx context.Context, operationID string, err error) {
	if operationID != "" && (errors.Is(err, model.ErrNotFound) || errors.Is(err, model.ErrConflict)) {
		final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = s.DB.Operations.UnavailableOperationDownload(final, operationID)
	}
}

// Following a saved preparation never starts an uncached download. It also
// cannot reuse an object ID after the administrator changes provider accounts.
func (s *catalogService) CheckOperationDownload(ctx context.Context, id string, selectedFiles ...string) (model.CatalogDownload, error) {
	file := ""
	if len(selectedFiles) > 0 {
		file = selectedFiles[0]
	}
	return s.CheckOperationDownloadSelection(ctx, id, file, nil)
}

// CheckOperationDownloadSelection continues a saved download preparation while
// allowing callers to switch between a single file, all files as an archive, or
// clearing a prior archive selection back to file choice (allFiles = false).
func (s *catalogService) CheckOperationDownloadSelection(ctx context.Context, id, file string, allFiles *bool) (result model.CatalogDownload, checkErr error) {
	if file != "" && allFiles != nil && *allFiles {
		return model.CatalogDownload{}, model.ErrInvalid
	}
	if len(file) > 4096 {
		return model.CatalogDownload{}, model.ErrInvalid
	}
	defer func() {
		s.retireUnavailableOperationDownload(ctx, id, checkErr)
	}()
	saved, err := s.DB.Operations.OperationDownload(ctx, id)
	if err != nil {
		return model.CatalogDownload{}, err
	}
	config, err := s.DB.AIOConfigCached(ctx)
	if err != nil {
		return model.CatalogDownload{}, err
	}
	secret := config.DebridSecret(saved.Input.Service)
	key, err := s.key(ctx, secret)
	if err != nil {
		return model.CatalogDownload{}, err
	}
	if key == "" || fingerprint(key) != saved.Account {
		return model.CatalogDownload{}, model.ErrConflict
	}
	if file != "" {
		saved.Input.File = file
		saved.Input.AllFiles = false
	} else if allFiles != nil {
		saved.Input.AllFiles = *allFiles
		saved.Input.File = ""
	}
	saved.Input.AllowUncached = false
	return s.catalogDownload(ctx, saved.WorkID, saved.Input, id, saved.Account, nil)
}
