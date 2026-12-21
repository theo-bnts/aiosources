package aiosources

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/buildinfo"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/software"
	"github.com/theo-bnts/aiosources/internal/store"
)

type softwareSync struct {
	*serviceRuntime
	SoftwareHTTP             *http.Client
	SoftwareNVDMetaURL       string
	SoftwareNVDDumpURL       string
	SoftwareNVDAPIBase       string
	SoftwareWinGetURL        string
	SoftwareWinGetIndexURL   string
	SoftwareWinGetCacheBase  string
	SoftwareHomebrewURL      string
	SoftwareCaskFlowIconsURL string
}

const (
	softwareNVDMetaURL          = "https://nvd.nist.gov/feeds/json/cpe/2.0/nvdcpe-2.0.meta"
	softwareNVDDumpURL          = "https://nvd.nist.gov/feeds/json/cpe/2.0/nvdcpe-2.0.tar.gz"
	softwareNVDAPIBase          = "https://services.nvd.nist.gov/rest/json/cpes/2.0"
	softwareWinGetURL           = "https://codeload.github.com/microsoft/winget-pkgs/tar.gz/refs/heads/master"
	softwareWinGetIndexURL      = "https://cdn.winget.microsoft.com/cache/source.msix"
	softwareWinGetCacheBase     = "https://cdn.winget.microsoft.com/cache"
	softwareHomebrewURL         = "https://formulae.brew.sh/api/cask.json"
	softwareCaskFlowIconsURL    = "https://raw.githubusercontent.com/alielsokary/CaskFlow/icons/icons.json"
	softwareAgent               = "AIOSources/" + buildinfo.Release + " (+https://github.com/theo-bnts/aiosources)"
	softwareNVDPaceNoKey        = 6200 * time.Millisecond // NIST limit: 5 requests per 30s without API key
	softwareNVDPaceWithKey      = 650 * time.Millisecond  // NIST limit: 50 requests per 30s with API key
	softwareNVDPageSize         = 2000
	softwareMaxIncrementalPages = 25
)

func trustedSoftwareExport(r *http.Request, via []*http.Request) error {
	host := strings.ToLower(r.URL.Hostname())
	port := r.URL.Port()
	if len(via) > 5 || r.URL.Scheme != "https" || r.URL.User != nil || (port != "" && port != "443") ||
		!(host == "nvd.nist.gov" ||
			host == "services.nvd.nist.gov" ||
			host == "codeload.github.com" ||
			host == "cdn.winget.microsoft.com" ||
			host == "raw.githubusercontent.com" ||
			host == "formulae.brew.sh") {
		return errors.New("untrusted software export redirect")
	}
	return nil
}

type softwareError struct {
	message string
	retryAt time.Time
}

func (e *softwareError) Error() string { return e.message }

var errSoftwareIncrementalFallback = errors.New("nvd incremental fallback required")

func (s *softwareSync) SoftwareState() bool { return s.jobRunning(jobSoftware) }

func (s *softwareSync) StartSoftware(ctx context.Context, trigger string) error {
	if trigger != "manual" && trigger != "automatic" {
		return model.ErrInvalid
	}
	c, err := s.DB.AIOConfig(ctx)
	if err != nil {
		return err
	}
	if c.SoftwareNVDSecret != "" {
		if _, err = s.key(ctx, c.SoftwareNVDSecret); err != nil {
			return err
		}
	}
	return s.startJob(jobSoftware, func(ctx context.Context) error { return s.SyncSoftware(ctx, trigger) })
}

func (s *softwareSync) StopSoftware() { s.stopJob(jobSoftware) }

func (s *softwareSync) softwareNVDMetaEndpoint() string {
	if s.SoftwareNVDMetaURL != "" {
		return s.SoftwareNVDMetaURL
	}
	return softwareNVDMetaURL
}

func (s *softwareSync) softwareNVDDumpEndpoint() string {
	if s.SoftwareNVDDumpURL != "" {
		return s.SoftwareNVDDumpURL
	}
	return softwareNVDDumpURL
}

func (s *softwareSync) softwareNVDAPIEndpoint() string {
	if s.SoftwareNVDAPIBase != "" {
		return strings.TrimRight(s.SoftwareNVDAPIBase, "/")
	}
	return softwareNVDAPIBase
}

func (s *softwareSync) softwareWinGetEndpoint() string {
	if s.SoftwareWinGetURL != "" {
		return s.SoftwareWinGetURL
	}
	return softwareWinGetURL
}

func (s *softwareSync) softwareHomebrewEndpoint() string {
	if s.SoftwareHomebrewURL != "" {
		return s.SoftwareHomebrewURL
	}
	return softwareHomebrewURL
}

func (s *softwareSync) softwareWinGetIndexEndpoint() string {
	if s.SoftwareWinGetIndexURL != "" {
		return s.SoftwareWinGetIndexURL
	}
	return softwareWinGetIndexURL
}

func (s *softwareSync) softwareWinGetCacheBaseEndpoint() string {
	if s.SoftwareWinGetCacheBase != "" {
		return strings.TrimRight(s.SoftwareWinGetCacheBase, "/")
	}
	return softwareWinGetCacheBase
}

func (s *softwareSync) softwareCaskFlowIconsEndpoint() string {
	if s.SoftwareCaskFlowIconsURL != "" {
		return s.SoftwareCaskFlowIconsURL
	}
	return softwareCaskFlowIconsURL
}

func (s *softwareSync) softwareUsingCustomURLs() bool {
	return s.SoftwareNVDMetaURL != "" || s.SoftwareNVDDumpURL != "" || s.SoftwareNVDAPIBase != "" ||
		s.SoftwareWinGetURL != "" || s.SoftwareWinGetIndexURL != "" || s.SoftwareWinGetCacheBase != "" ||
		s.SoftwareHomebrewURL != "" || s.SoftwareCaskFlowIconsURL != ""
}

func (s *softwareSync) softwareNVDPace(hasKey bool) time.Duration {
	if s.SoftwareNVDAPIBase != "" {
		return time.Millisecond
	}
	if hasKey {
		return softwareNVDPaceWithKey
	}
	return softwareNVDPaceNoKey
}

func (s *softwareSync) SyncSoftware(ctx context.Context, trigger string) (syncErr error) {
	if trigger != "manual" && trigger != "automatic" {
		return model.ErrInvalid
	}
	release, locked, err := s.DB.AIOLock(ctx, "software")
	if err != nil {
		return err
	}
	if !locked {
		return model.ErrBusy
	}
	defer release()

	c, err := s.DB.AIOConfig(ctx)
	if err != nil {
		return err
	}
	if trigger == "automatic" {
		if !c.SoftwareEnabled {
			return nil
		}
		due, err := s.DB.Metadata.Software.SoftwareDue(ctx, c.SoftwareMinutes)
		if err != nil || !due {
			return err
		}
	}

	nvdAPIKey := ""
	if c.SoftwareNVDSecret != "" {
		nvdAPIKey, err = s.key(ctx, c.SoftwareNVDSecret)
		if err != nil {
			return err
		}
	}

	if trigger == "automatic" {
		initialState, err := s.DB.Metadata.Software.SoftwareStatus(ctx)
		if err != nil {
			return err
		}
		if initialState.RetryAt != nil && initialState.RetryAt.After(time.Now()) {
			return nil
		}
	}

	h, err := s.beginOperation(ctx, "metadata", "software", trigger, "software", "software")
	if err != nil {
		return err
	}
	defer func() {
		h.finish(ctx, syncErr)
		final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		errMsg := ""
		if syncErr != nil && !errors.Is(syncErr, context.Canceled) {
			var se *softwareError
			retryAt := time.Now().Add(15 * time.Minute)
			msg := "Software information update failed. Saved progress is preserved."
			if errors.As(syncErr, &se) && se.message != "" {
				msg = se.message
				if !se.retryAt.IsZero() {
					retryAt = se.retryAt
				}
			}
			errMsg = msg
			_ = s.DB.Metadata.Software.FailSoftwareUpdate(final, msg, retryAt)
		} else if errors.Is(syncErr, context.Canceled) {
			_ = s.DB.Metadata.Software.FailSoftwareUpdate(final, "Software information update interrupted. Saved progress is preserved.", time.Now().Add(5*time.Minute))
		}
		_ = s.DB.Metadata.Software.RecordSoftwareInformationActivity(final, syncErr, errMsg, h.run.Processed)
	}()

	state, err := s.DB.Metadata.Software.SoftwareStatus(ctx)
	if err != nil {
		return err
	}

	sel := software.SelectionFromConfig(c)
	needReproject := !state.Complete || state.NeedsFullImport || (state.Selection != "" && state.Selection != sel.Key())
	recoveryReason := state.RecoveryReason
	if c.SoftwareIncludeNVD && state.NVDChangesThrough != nil && time.Since(*state.NVDChangesThrough) > software.MaxNVDIncrementalWindow {
		recoveryReason = "nvd_window_exceeded"
	}

	gen, err := s.DB.Metadata.Software.BeginSoftwareSync(ctx, sel, recoveryReason)
	if err != nil {
		return err
	}

	var syncMeta store.SoftwareSyncMeta
	sourcesUpdated := 0
	progressReset := false
	markImporting := func() error {
		if progressReset {
			return nil
		}
		if err := s.DB.Metadata.Software.BeginSoftwareStaging(ctx); err != nil {
			return err
		}
		progressReset = true
		return nil
	}

	// 1. NIST NVD Official CPE Dictionary 2.0 (optional, ON by default).
	if c.SoftwareIncludeNVD {
		updated, err := s.syncSoftwareNVD(ctx, h, state, gen, nvdAPIKey, &syncMeta, markImporting)
		if err != nil {
			return err
		}
		if updated {
			sourcesUpdated++
		}
	}

	// 2. Microsoft WinGet (microsoft/winget-pkgs, streaming tar.gz).
	wingetUpdated, err := s.syncSoftwareWinGet(ctx, h, state, gen, &syncMeta, markImporting)
	if err != nil {
		return err
	}
	if wingetUpdated {
		sourcesUpdated++
	}

	// 3. Homebrew Cask (formulae.brew.sh/api/cask.json).
	brewUpdated, err := s.syncSoftwareHomebrew(ctx, h, state, gen, &syncMeta, markImporting)
	if err != nil {
		return err
	}
	if brewUpdated {
		sourcesUpdated++
	}

	// 4. Optional lightweight remote icon indexes: CaskFlow (256x256 PNG) and
	// Microsoft WinGet (official CDN icon references). Zero image bytes stored.
	if c.SoftwareIncludeIcons {
		caskFlowUpdated, err := s.syncSoftwareCaskFlowIcons(ctx, h, state, gen, &syncMeta, markImporting)
		if err != nil {
			return err
		}
		if caskFlowUpdated {
			sourcesUpdated++
		}
		winGetIconsUpdated, err := s.syncSoftwareWinGetIcons(ctx, h, state, gen, &syncMeta, markImporting)
		if err != nil {
			return err
		}
		if winGetIconsUpdated {
			sourcesUpdated++
		}
	} else if state.IconsIndexed > 0 || state.WinGetIconsIndexed > 0 || state.CaskFlowIconsIndexed > 0 ||
		state.Icons > 0 || state.WinGetIconsSyncedAt != nil || state.CaskFlowIconsSyncedAt != nil ||
		state.WinGetIconsETag != "" || state.CaskFlowIconsETag != "" {
		if err = markImporting(); err != nil {
			return err
		}
		if err = s.DB.Metadata.Software.ClearSoftwareIcons(ctx); err != nil {
			return err
		}
		needReproject = true
	}

	if sourcesUpdated > 0 {
		h.run.Results["sources_synced"] = int64(sourcesUpdated)
	}
	if sourcesUpdated == 0 && !needReproject {
		h.checkpoint(ctx, "up_to_date")
		return s.DB.Metadata.Software.TouchSoftwareCheck(ctx, syncMeta)
	}

	// Phase: Deterministic cross-source fusion and projection into aio_works.
	if err = s.DB.Metadata.Software.SetSoftwarePhase(ctx, "merging"); err != nil {
		return err
	}
	h.checkpoint(ctx, "software_merging")
	entries, icons, err := s.DB.Metadata.Software.LoadSoftwareStaging(ctx, c.SoftwareIncludeNVD, c.SoftwareIncludeIcons)
	if err != nil {
		return err
	}
	merged, mStats := software.MergeCatalog(entries, icons, sel)

	if err = s.DB.Metadata.Software.SetSoftwarePhase(ctx, "projecting"); err != nil {
		return err
	}
	h.checkpoint(ctx, "software_projecting")
	lastHistory := time.Now()
	if err = s.DB.Metadata.Software.ProjectSoftwareCatalog(ctx, gen, merged, mStats.Filtered, func(projected int64) {
		h.run.Processed += projected
		if time.Since(lastHistory) >= 5*time.Second {
			h.checkpoint(ctx, "software_projecting")
			lastHistory = time.Now()
		}
	}); err != nil {
		return err
	}

	// Phase: Atomic swap/cleanup of stale rows while preserving active reviews.
	if err = s.DB.Metadata.Software.SetSoftwarePhase(ctx, "cleanup"); err != nil {
		return err
	}
	h.checkpoint(ctx, "software_cleanup")
	if err = s.DB.Metadata.Software.FinishSoftwareSync(ctx, gen, syncMeta, sel); err != nil {
		return err
	}
	h.checkpoint(ctx, "completed")
	return nil
}
