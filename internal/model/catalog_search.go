package model

import (
	"slices"
	"time"
)

// CatalogSearchFilters apply to local metadata, independently of release filters.
// A year selects any known release year, or a year within a series' known span.
type CatalogSearchFilters struct {
	Type               string
	Year               int
	Language           string
	IncludeUnavailable bool
}

// Type narrows a direct torrent search only: the releases of a title share its type.
type CatalogReleaseFilters struct {
	StreamPreferences StreamPreferences
	Type              string
	CachedOnly        bool
	DeferCache        bool
	SkipSeeders       bool
	ConfirmSeeders    bool
}

func (f CatalogReleaseFilters) SortsBySeeders() bool {
	return slices.ContainsFunc(f.StreamPreferences.Sorting, func(r ResultSort) bool { return r.Field == "seeders" })
}

func (f CatalogReleaseFilters) Valid() bool {
	return validBoundedStreamPreferences(f.StreamPreferences, !f.SkipSeeders)
}

// CatalogTitle is a local, identified title. It never contains source payloads
// or account credentials. The media type determines the selection controls.
type CatalogTitle struct {
	Ranking            *CatalogSearchRanking `json:"ranking,omitempty"`
	MusicBrainz        string                `json:"musicbrainz,omitempty"`
	Artists            []string              `json:"artists,omitempty"`
	MusicType          string                `json:"music_type,omitempty"`
	Labels             []string              `json:"labels,omitempty"`
	DiscogsIDs         []string              `json:"discogs_ids,omitempty"`
	WikidataID         string                `json:"wikidata_id,omitempty"`
	IGDB               string                `json:"igdb,omitempty"`
	Platforms          []GamePlatform        `json:"platforms,omitempty"`
	SoftwareKey        string                `json:"software_key,omitempty"`
	Vendor             string                `json:"vendor,omitempty"`
	SoftwarePlatforms  []string              `json:"software_platforms,omitempty"`
	Description        string                `json:"description,omitempty"`
	License            string                `json:"license,omitempty"`
	LatestVersion      string                `json:"latest_version,omitempty"`
	NVDCPE             string                `json:"nvd_cpe,omitempty"`
	WinGetID           string                `json:"winget_id,omitempty"`
	HomebrewCask       string                `json:"homebrew_cask,omitempty"`
	OpenLibrary        string                `json:"openlibrary,omitempty"`
	Cover              string                `json:"cover,omitempty"`
	Authors            []string              `json:"authors,omitempty"`
	Selection          CatalogSelection      `json:"selection"`
	Seasons            []int                 `json:"seasons"`
	ID                 int64                 `json:"id"`
	Type               string                `json:"type"`
	Title              string                `json:"title"`
	Years              []int                 `json:"years"`
	TMDB               string                `json:"tmdb"`
	IMDb               string                `json:"imdb"`
	Releases           int64                 `json:"releases"`
	Episodes           int64                 `json:"episodes,omitempty"`
	SeasonCount        int64                 `json:"season_count,omitempty"`
	TorrentsPerEpisode float64               `json:"torrents_per_episode,omitempty"`
	TorrentsPerSeason  float64               `json:"torrents_per_season,omitempty"`
	Providers          []string              `json:"providers"`
}

// Ranking mirrors the catalog's SQL ordering so independently completed media
// searches can be combined without changing relevance or relying on labels.
type CatalogSearchRanking struct {
	Precision int     `json:"precision"`
	Relevance float32 `json:"relevance"`
	Year      int     `json:"year"`
}

type CatalogRelease struct {
	DownloadToken string                `json:"download_token,omitempty"`
	ProviderName  string                `json:"provider_name,omitempty"`
	Fingerprint   string                `json:"fingerprint"`
	OccurrenceID  string                `json:"occurrence_id"`
	Provider      string                `json:"provider"`
	Title         string                `json:"title"`
	Size          int64                 `json:"size"`
	PublishedAt   *time.Time            `json:"published_at,omitempty"`
	Languages     []string              `json:"languages"`
	Presentation  ReleasePresentation   `json:"presentation"`
	Services      []CatalogAvailability `json:"services"`
	Seeders       *CatalogSeeders       `json:"seeders,omitempty"`
}

// CatalogSeeders reports live or cached tracker seeder state for a release.
// State is "known" (Seeders >= 0), "checking" (pending stream update) or
// "unknown" (tracker unavailable, unsupported or unauthorized).
type CatalogSeeders struct {
	State    string `json:"state"`
	Seeders  *int   `json:"seeders,omitempty"`
	Leechers *int   `json:"leechers,omitempty"`
}

// ReleasePresentation contains only formatted public release information.
// Playback URLs, tracker addresses and provider credentials are never included.
type ReleasePresentation struct {
	Highlights []string `json:"highlights,omitempty"`
	Language   string   `json:"language,omitempty"`
	Details    []string `json:"details"`
}

// MaxCatalogArchiveFiles bounds server-streamed multi-file ZIP archives.
// Providers with native archive URLs (TorBox zip_link) are not subject to this cap.
const MaxCatalogArchiveFiles = 1000

type CatalogAvailability struct {
	FileCount        int    `json:"file_count,omitempty"`
	ArchiveAvailable bool   `json:"archive_available,omitempty"`
	ArchiveReason    string `json:"archive_reason,omitempty"`
	Service          string `json:"service"`
	State            string `json:"state"`
	CanAdd           bool   `json:"can_add"`
	Filename         string `json:"filename,omitempty"`
	Size             int64  `json:"size,omitempty"`
}

type CatalogAvailabilityItem struct {
	OccurrenceID     string `json:"occurrence_id"`
	DownloadToken    string `json:"download_token,omitempty"`
	SkipAvailability bool   `json:"skip_availability,omitempty"`
}

type CatalogAvailabilityInput struct {
	CatalogSelection
	SkipSeeders     bool                      `json:"skip_seeders,omitempty"`
	ResponseSeconds int                       `json:"response_seconds,omitempty"`
	Items           []CatalogAvailabilityItem `json:"items"`
}

type CatalogReleaseAvailability struct {
	OccurrenceID string              `json:"occurrence_id"`
	Service      CatalogAvailability `json:"service"`
}

type CatalogReleaseSeeders struct {
	OccurrenceID string         `json:"occurrence_id"`
	Seeders      CatalogSeeders `json:"seeders"`
}

type CatalogAvailabilityUpdate struct {
	Updates       []CatalogReleaseAvailability `json:"updates,omitempty"`
	SeederUpdates []CatalogReleaseSeeders      `json:"seeder_updates,omitempty"`
	// ServiceErrors explains, by service, why releases of the final update stay
	// unknown. It only holds fixed codes, never a provider message.
	ServiceErrors map[string]string `json:"service_errors,omitempty"`
	Done          bool              `json:"done,omitempty"`
}

type CatalogSelection struct {
	File     string `json:"file,omitempty"`
	AllFiles bool   `json:"all_files,omitempty"`
	Season   *int   `json:"season,omitempty"`
	Episode  *int   `json:"episode,omitempty"`
}

type CatalogDownloadInput struct {
	DownloadToken string `json:"download_token,omitempty"`
	CatalogSelection
	ResetSelection bool   `json:"-"`
	Fingerprint    string `json:"fingerprint"`
	OccurrenceID   string `json:"occurrence_id"`
	Service        string `json:"service"`
	AllowUncached  bool   `json:"allow_uncached"`
	PreparationID  string `json:"preparation_id,omitempty"`
}

// CatalogArchiveEntry describes one file inside a server-streamed ZIP archive.
// Provider links stay server-side and are never serialized to clients.
type CatalogArchiveEntry struct {
	Path        string `json:"-"`
	Size        int64  `json:"-"`
	Link        string `json:"-"`
	NeedsUnlock bool   `json:"-"`
}

type CatalogDownload struct {
	Files            []AIOFile              `json:"files,omitempty"`
	Archive          bool                   `json:"archive,omitempty"`
	ArchiveAvailable bool                   `json:"archive_available,omitempty"`
	ArchiveReason    string                 `json:"archive_reason,omitempty"`
	FileCount        int                    `json:"file_count,omitempty"`
	ArchiveEntries   []CatalogArchiveEntry  `json:"-"`
	Account          string                 `json:"-"`
	Service          string                 `json:"-"`
	ReleaseKey       string                 `json:"-"`
	Status           string                 `json:"status"`
	URL              string                 `json:"url,omitempty"`
	URLValidSeconds  int                    `json:"url_valid_seconds,omitempty"`
	Delivery         string                 `json:"delivery,omitempty"`
	Filename         string                 `json:"filename,omitempty"`
	Size             int64                  `json:"size,omitempty"`
	MediaType        string                 `json:"media_type,omitempty"`
	Scan             *VirusTotalEligibility `json:"scan,omitempty"`
	OperationID      string                 `json:"operation_id"`
	PreparationID    string                 `json:"preparation_id,omitempty"`
}

type OperationDownload struct {
	WorkID  int64                `json:"work_id"`
	Input   CatalogDownloadInput `json:"input"`
	Account string               `json:"-"`
}
