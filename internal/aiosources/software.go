package aiosources

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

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
	SoftwareWikidataQueryURL string
	SoftwareWikidataURL      string
	SoftwareCommonsURL       string
	wikimediaRate            metadataRequestLimiter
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
	softwareWikidataQueryURL    = "https://query.wikidata.org/sparql"
	softwareWikidataURL         = "https://www.wikidata.org/w/api.php"
	softwareCommonsURL          = "https://commons.wikimedia.org/w/api.php"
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
			host == "query.wikidata.org" ||
			host == "www.wikidata.org" ||
			host == "commons.wikimedia.org" ||
			host == "formulae.brew.sh") {
		return errors.New("untrusted software export redirect")
	}
	return nil
}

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

func (s *softwareSync) softwareWikidataQueryEndpoint() string {
	if s.SoftwareWikidataQueryURL != "" {
		return s.SoftwareWikidataQueryURL
	}
	return softwareWikidataQueryURL
}

func (s *softwareSync) softwareWikidataEndpoint() string {
	if s.SoftwareWikidataURL != "" {
		return s.SoftwareWikidataURL
	}
	return softwareWikidataURL
}

func (s *softwareSync) softwareCommonsEndpoint() string {
	if s.SoftwareCommonsURL != "" {
		return s.SoftwareCommonsURL
	}
	return softwareCommonsURL
}

func (s *softwareSync) softwareRedirect() func(*http.Request, []*http.Request) error {
	if s.SoftwareNVDMetaURL != "" || s.SoftwareNVDDumpURL != "" || s.SoftwareNVDAPIBase != "" ||
		s.SoftwareWinGetURL != "" || s.SoftwareWinGetIndexURL != "" || s.SoftwareWinGetCacheBase != "" ||
		s.SoftwareHomebrewURL != "" || s.SoftwareCaskFlowIconsURL != "" ||
		s.SoftwareWikidataQueryURL != "" || s.SoftwareWikidataURL != "" || s.SoftwareCommonsURL != "" {
		return nil
	}
	return trustedSoftwareExport
}

func (s *softwareSync) softwareRequest(phase, label, endpoint string) catalogRequest {
	return catalogRequest{client: s.SoftwareHTTP, redirect: s.softwareRedirect(), phase: phase, label: label, endpoint: endpoint, header: http.Header{}, kept: progressPreserved}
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

// softwareSourceSync reads one source and tells whether its staged entries changed.
type softwareSourceSync func(context.Context, *operationHistory, model.SoftwareStatus, int64, func() error) (bool, error)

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

	h, err := s.beginOperation(ctx, "metadata", "software", trigger, "", "software")
	if err != nil {
		return err
	}
	attempt := 0
	var warnings store.SoftwareWarnings
	defer func() {
		h.finish(ctx, syncErr)
		final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		message := ""
		if syncErr != nil {
			var retryAt time.Time
			var requested bool
			message, retryAt, requested = s.catalogFailure(final, "Software", progressPreserved, syncErr, attempt)
			_ = s.DB.Metadata.Software.FailSoftwareUpdate(final, message, retryAt, requested)
		}
		_ = s.DB.Metadata.Software.RecordSoftwareInformationActivity(final, syncErr, message, h.run.Processed, warnings)
	}()

	state, err := s.DB.Metadata.Software.SoftwareStatus(ctx)
	if err != nil {
		return err
	}
	if state.ProviderRetryAt != nil && state.ProviderRetryAt.After(time.Now()) {
		return &catalogError{message: "A software source requested a waiting period. Saved progress is preserved.", retryAt: *state.ProviderRetryAt}
	}

	sel := software.SelectionFromConfig(c)
	needReproject := !state.Complete || state.NeedsFullImport || state.MergeGeneration > 0 || (state.Selection != "" && state.Selection != sel.Key())
	recoveryReason := state.RecoveryReason
	if c.SoftwareIncludeNVD && state.NVDChangesThrough != nil && time.Since(*state.NVDChangesThrough) > software.MaxNVDIncrementalWindow {
		recoveryReason = "nvd_window_exceeded"
	}

	gen, attempt, err := s.DB.Metadata.Software.BeginSoftwareSync(ctx, sel, recoveryReason)
	if err != nil {
		return err
	}

	sourcesUpdated := 0
	staged := false
	markImporting := func() error {
		if staged {
			return nil
		}
		if err := s.DB.Metadata.Software.BeginSoftwareStaging(ctx); err != nil {
			return err
		}
		staged, warnings.Imported = true, true
		return nil
	}

	// 1. NIST NVD Official CPE Dictionary 2.0 (optional, ON by default).
	if c.SoftwareIncludeNVD {
		updated, err := s.syncSoftwareNVD(ctx, h, state, gen, nvdAPIKey, &warnings, markImporting)
		if err != nil {
			return err
		}
		if updated {
			sourcesUpdated++
		}
	}

	// 2. Microsoft WinGet (microsoft/winget-pkgs, streaming tar.gz).
	// 3. Homebrew Cask (formulae.brew.sh/api/cask.json).
	for _, sync := range []softwareSourceSync{s.syncSoftwareWinGet, s.syncSoftwareHomebrew} {
		updated, err := sync(ctx, h, state, gen, markImporting)
		if err != nil {
			return err
		}
		if updated {
			sourcesUpdated++
		}
	}

	// 4. Optional lightweight remote icon indexes: CaskFlow (256x256 PNG),
	// Microsoft WinGet (official CDN icon references) and Wikidata (Wikimedia
	// Commons images). Zero image bytes stored.
	if c.SoftwareIncludeIcons {
		for _, sync := range []softwareSourceSync{s.syncSoftwareCaskFlowIcons, s.syncSoftwareWinGetIcons, s.syncSoftwareWikidataIcons} {
			updated, err := sync(ctx, h, state, gen, markImporting)
			var unavailable *catalogError
			if errors.As(err, &unavailable) {
				// Icons are decorative: keep the known ones, publish the software
				// and read this index again at the next update.
				warnings.IconsUnavailable = true
				h.run.Errors++
				continue
			}
			if err != nil {
				return err
			}
			if updated {
				sourcesUpdated++
			}
		}
	} else if state.IconsIndexed > 0 || state.WinGetIconsIndexed > 0 || state.CaskFlowIconsIndexed > 0 || state.WikidataIconsIndexed > 0 ||
		state.Icons > 0 || state.WinGetIconsSyncedAt != nil || state.CaskFlowIconsSyncedAt != nil || state.WikidataIconsSyncedAt != nil ||
		state.WinGetIconsETag != "" || state.CaskFlowIconsETag != "" {
		if err = markImporting(); err != nil {
			return err
		}
		if err = s.DB.Metadata.Software.ClearSoftwareIcons(ctx); err != nil {
			return err
		}
	}

	if sourcesUpdated > 0 {
		h.run.Results["sources_synced"] = int64(sourcesUpdated)
	}
	if !staged && !needReproject {
		h.checkpoint(ctx, "up_to_date")
		return s.DB.Metadata.Software.TouchSoftwareCheck(ctx)
	}

	// Phase: Deterministic cross-source fusion staged into sw_catalog (skipped
	// when resuming an interrupted projection whose sources did not change).
	projGen := int64(0)
	if !staged && state.MergeGeneration > 0 && (state.Selection == "" || state.Selection == sel.Key()) {
		projGen = state.MergeGeneration
	} else {
		if err = s.DB.Metadata.Software.SetSoftwarePhase(ctx, "merging"); err != nil {
			return err
		}
		h.checkpoint(ctx, "software_merging")
		entries, icons, err := s.DB.Metadata.Software.LoadSoftwareStaging(ctx, c.SoftwareIncludeNVD, c.SoftwareIncludeIcons)
		if err != nil {
			return err
		}
		merged, mStats := software.MergeCatalog(entries, icons, sel)
		entries, icons = nil, nil
		if err = s.DB.Metadata.Software.StageMergedSoftwareCatalog(ctx, gen, merged, mStats); err != nil {
			return err
		}
		merged = nil
		projGen = gen
	}

	if err = s.DB.Metadata.Software.SetSoftwarePhase(ctx, "projecting"); err != nil {
		return err
	}
	h.checkpoint(ctx, "software_projecting")
	lastHistory := time.Now()
	if err = s.DB.Metadata.Software.ProjectSoftwareCatalog(ctx, projGen, func(projected int64) {
		h.run.Processed += projected
		if c.AutoMatch {
			s.queueAutomaticMatching(ctx)
		}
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
	if err = s.DB.Metadata.Software.FinishSoftwareSync(ctx, gen, projGen, sel); err != nil {
		return err
	}
	if c.AutoMatch {
		s.queueAutomaticMatching(ctx)
	}
	h.checkpoint(ctx, "completed")
	return nil
}
