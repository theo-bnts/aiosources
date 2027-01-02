package model

import "time"

// Credential values never enter configuration or API responses. References
// resolve through the same encrypted vault as collection credentials.
type AIOConfig struct {
	Revision           int64  `json:"revision"`
	TMDBSecret         string `json:"tmdb_secret"`
	IGDBClientIDSecret string `json:"igdb_client_id_secret"`
	// Legacy plaintext client ID retained only to migrate pre-existing v2 settings
	// into an encrypted secret automatically on startup or save.
	IGDBClientID             string                `json:"igdb_client_id,omitempty" form:"optional"`
	IGDBSecret               string                `json:"igdb_secret"`
	IGDBEnabled              bool                  `json:"igdb_enabled"`
	IGDBMinutes              int                   `json:"igdb_minutes"`
	IGDBRequestsPerSecond    int                   `json:"igdb_requests_per_second"`
	IGDBReconcileDays        int                   `json:"igdb_reconcile_days"`
	SoftwareEnabled          bool                  `json:"software_enabled"`
	SoftwareMinutes          int                   `json:"software_minutes"`
	SoftwareNVDSecret        string                `json:"software_nvd_secret"`
	SoftwareIncludeNVD       bool                  `json:"software_include_nvd"`
	SoftwareExcludePlugins   bool                  `json:"software_exclude_plugins"`
	SoftwareIncludeOS        bool                  `json:"software_include_os"`
	SoftwareIncludeIcons     bool                  `json:"software_include_icons"`
	SoftwarePlatforms        []string              `json:"software_platforms"`
	AllDebridSecret          string                `json:"alldebrid_secret"`
	TorBoxSecret             string                `json:"torbox_secret"`
	DebridLinkSecret         string                `json:"debridlink_secret"`
	DeepbridSecret           string                `json:"deepbrid_secret"`
	PremiumizeSecret         string                `json:"premiumize_secret"`
	RealDebridSecret         string                `json:"realdebrid_secret"`
	AutoSync                 bool                  `json:"auto_sync"`
	AutoMatch                bool                  `json:"auto_match"`
	AutoSeeders              bool                  `json:"auto_seeders"`
	AutoCache                bool                  `json:"auto_cache"`
	OpenLibraryEnabled       bool                  `json:"openlibrary_enabled"`
	OpenLibraryMinutes       int                   `json:"openlibrary_minutes"`
	OpenLibraryRelevantOnly  bool                  `json:"openlibrary_relevant_only"`
	OpenLibraryLanguages     []string              `json:"openlibrary_languages"`
	MusicBrainzEnabled       bool                  `json:"musicbrainz_enabled"`
	MusicBrainzSecret        string                `json:"musicbrainz_secret"`
	MusicBrainzMinutes       int                   `json:"musicbrainz_minutes"`
	MusicBrainzOfficialOnly  bool                  `json:"musicbrainz_official_only"`
	MusicBrainzExcludeSpoken bool                  `json:"musicbrainz_exclude_spoken"`
	MusicBrainzIncludeCovers bool                  `json:"musicbrainz_include_covers"`
	MusicBrainzTypes         []string              `json:"musicbrainz_types"`
	MusicBrainzLanguages     []string              `json:"musicbrainz_languages"`
	SyncMinutes              int                   `json:"sync_minutes"`
	MatchSeconds             int                   `json:"match_seconds"`
	TMDBRequestsPerSecond    int                   `json:"tmdb_requests_per_second"`
	CacheMinutes             int                   `json:"cache_minutes"`
	UncachedMode             string                `json:"uncached_mode"`
	UncachedPercent          int                   `json:"uncached_percent"`
	UncachedMinutes          int                   `json:"uncached_minutes"`
	ResponseSeconds          int                   `json:"response_seconds"`
	Trackers                 map[string]AIOTracker `json:"trackers"`
}

// An uncached answer lasts for a share of the release age, or a fixed time.
const (
	UncachedReleaseAge = "release_age"
	UncachedFixed      = "fixed"
)

// AvailabilityWindow tells which saved debrid answers can still be used at one
// moment. A request keeps its window, so the answers it receives stay usable
// until it ends. Without a limit of their own, uncached answers last as long as
// cached ones.
type AvailabilityWindow struct {
	After           time.Time
	At              time.Time
	UncachedPercent int
	UncachedMinutes int
}

func (c AIOConfig) AvailabilityWindow(now time.Time) AvailabilityWindow {
	window := AvailabilityWindow{After: now.Add(-time.Duration(c.CacheMinutes) * time.Minute), At: now}
	if c.UncachedMode == UncachedFixed {
		window.UncachedMinutes = c.UncachedMinutes
	} else {
		window.UncachedPercent = c.UncachedPercent
	}
	return window
}

type AIOTracker struct {
	Private        bool   `json:"private"`
	AnnounceSecret string `json:"announce_secret"`
	// Read previous v2 settings only; the service converts them to an encrypted
	// full announce URL before publishing configuration or serving streams.
	Announce      string `json:"announce,omitempty" form:"optional"`
	PasskeySecret string `json:"passkey_secret,omitempty" form:"optional"`
}
type AIOWork struct {
	MusicBrainz      string              `json:"musicbrainz,omitempty"`
	Music            MusicInformation    `json:"music,omitzero"`
	IGDB             string              `json:"igdb,omitempty"`
	Game             GameInformation     `json:"game,omitzero"`
	SoftwareKey      string              `json:"software_key,omitempty"`
	Software         SoftwareInformation `json:"software,omitzero"`
	LocalizedPosters map[string]string   `json:"localized_posters,omitempty"`
	OpenLibrary      string              `json:"openlibrary,omitempty"`
	PosterPath       string              `json:"poster_path,omitempty"`
	Book             BookInformation     `json:"book,omitzero"`
	LocalizedTitles  map[string]string   `json:"localized_titles"`
	OriginalLanguage string              `json:"original_language,omitempty"`
	DisplayTitle     string              `json:"display_title"`
	Adult            bool                `json:"adult"`
	ID               int64               `json:"id"`
	Type             string              `json:"type"`
	TMDB             string              `json:"tmdb"`
	IMDb             string              `json:"imdb"`
	TVDB             string              `json:"tvdb"`
	Titles           []string            `json:"titles"`
	Years            []int               `json:"years"`
	SeasonYears      map[int]int         `json:"season_years"`
	EpisodeYears     map[string]int      `json:"episode_years"`
	Revision         int64               `json:"revision"`
}
type AIORecord struct {
	IdentificationType          string              `json:"-"`
	MusicInformationPending     bool                `json:"-"`
	MusicHints                  MusicHints          `json:"-"`
	MusicBrainz                 string              `json:"musicbrainz,omitempty"`
	SoftwareInformationPending  bool                `json:"-"`
	SoftwareHints               SoftwareHints       `json:"-"`
	SoftwareKey                 string              `json:"software_key,omitempty"`
	GameHints                   GameHints           `json:"-"`
	IGDB                        string              `json:"igdb,omitempty"`
	TMDBType                    string              `json:"-"`
	VideoType                   string              `json:"-"`
	BookInformationPending      bool                `json:"-"`
	BookHints                   BookHints           `json:"-"`
	MatchingPolicy              MatchingPolicy      `json:"-"`
	Presentation                map[string][]string `json:"-"`
	SubtitleLanguages           []string            `json:"-"`
	PropagatedLanguages         []string            `json:"-"`
	PropagatedSubtitleLanguages []string            `json:"-"`
	OriginalLanguage            string              `json:"-"`
	Bitrate                     float64             `json:"-"`
	ReviewedEpisode             bool                `json:"reviewed_episode,omitempty"`
	Normalized                  string              `json:"-"`
	QueueVersion                int64               `json:"-"`
	ReviewRevision              int64               `json:"-"`
	Provider                    string              `json:"provider"`
	SourceID                    string              `json:"source_id"`
	Title                       string              `json:"title"`
	Hash                        string              `json:"hash"`
	Size                        int64               `json:"size"`
	IMDb                        string              `json:"imdb"`
	TMDB                        string              `json:"tmdb"`
	TVDB                        string              `json:"tvdb"`
	MAL                         string              `json:"mal"`
	Season                      *int                `json:"season"`
	Episode                     *int                `json:"episode"`
	Year                        *int                `json:"-"`
	Languages                   []string            `json:"languages"`
	PublishedAt                 *time.Time          `json:"published_at,omitempty"`
	DurationSeconds             float64             `json:"duration_seconds,omitempty"`
	Fingerprint                 string              `json:"fingerprint"`
}

// Eligibility belongs in candidate discovery, before the bounded safety cap.
// Otherwise impossible homonyms can hide the one year-compatible work.
// CandidateSearch looks up candidates in the snapshot of the current search.
// The boolean reports whether more candidates exist than could be returned.
type CandidateSearch func(AIOCandidateFilter) ([]AIOWork, bool, error)

type AIOCandidateFilter struct {
	MusicBrainz                   string
	DiscogsID                     string
	WikidataID                    string
	Barcode                       string
	CatalogNumber                 string
	MusicArtists                  []string
	IGDB                          string
	SoftwareKey                   string
	WinGetID                      string
	HomebrewCask                  string
	NVDCPE                        string
	Titles                        []string
	BookReadings                  []BookReading
	ISBN, OpenLibrary             string
	Title, TMDB, IMDb, TVDB, Type string
	Year                          *int
	Seasons                       []int
	Episode                       *int
	ExactOnly                     bool
}

// BookReading is one way to split a release name into a title and its authors.
// Every author must be credited. Without authors, the title is the whole name.
type BookReading struct {
	Title   string
	Authors []string
}

type AIOSeasonRequest struct {
	TMDB   string `json:"tmdb_id"`
	Season int    `json:"season"`
}

type BookHints struct {
	OpenLibrary   string   `json:"openlibrary,omitempty"`
	ISBNs         []string `json:"isbns,omitempty"`
	Title         string   `json:"title,omitempty"`
	Kind          string   `json:"kind,omitempty"`
	Author        string   `json:"author,omitempty"`
	ISBN          string   `json:"isbn,omitempty"`
	Format        string   `json:"format,omitempty"`
	Categories    []int    `json:"categories,omitempty"`
	CategoryNames []string `json:"category_names,omitempty"`
}

type BookInformation struct {
	YearVerified  bool     `json:"-"`
	AuthorAliases []string `json:"author_aliases,omitempty"`
	AuthorKeys    []string `json:"author_keys,omitempty"`
	Authors       []string `json:"authors,omitempty"`
	Cover         int64    `json:"cover,omitempty"`
	Languages     []string `json:"languages,omitempty"`
}

type OpenLibraryStatus struct {
	Selection      string     `json:"-"`
	ExportPhase    int        `json:"-"`
	PhaseSnapshot  string     `json:"-"`
	PhaseETag      string     `json:"-"`
	PhasePosition  int64      `json:"-"`
	Filtered       int64      `json:"filtered"`
	NextUpdate     *time.Time `json:"next_update"`
	Generation     int64      `json:"-"`
	SnapshotAt     *time.Time `json:"snapshot_at"`
	DataComplete   bool       `json:"-"`
	ChangesThrough *time.Time `json:"changes_through"`
	LastImport     *time.Time `json:"last_import"`
	Pending        int64      `json:"pending"`
	CatchingUp     bool       `json:"catching_up"`
	NeedsExport    bool       `json:"needs_export"`
	Skipped        int64      `json:"skipped"`
	Complete       bool       `json:"complete"`
	Snapshot       string     `json:"snapshot,omitempty"`
	Position       int64      `json:"position"`
	Imported       int64      `json:"imported"`
	Works          int64      `json:"works"`
	Editions       int64      `json:"editions"`
	Authors        int64      `json:"authors"`
	LastSync       *time.Time `json:"last_sync"`
	Error          string     `json:"error,omitempty"`
	Running        bool       `json:"running"`
}

type AIOMatchResult struct {
	Record         AIORecord
	Status, Reason string
	Work           *AIOWork
	Seasons        []AIOSeasonRequest
}
type AIOFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	ID   int64  `json:"-"`
	Link string `json:"-"`
}
type AIOAvailability struct {
	Shareable  bool      `json:"-"`
	Generation int64     `json:"-"`
	Hash       string    `json:"hash"`
	Cached     bool      `json:"cached"`
	CheckedAt  time.Time `json:"checked_at"`
	Files      []AIOFile `json:"files,omitempty"`
}

// TrackerSeeder caches a tracker scrape observation scoped by its source and an
// irreversible fingerprint of the instance's announce URL for that source.
// Raw announce URLs and passkeys are never stored.
type TrackerSeeder struct {
	Generation int64     `json:"-"`
	Scope      string    `json:"-"`
	Hash       string    `json:"hash"`
	Seeders    *int      `json:"seeders,omitempty"`
	Leechers   *int      `json:"leechers,omitempty"`
	CheckedAt  time.Time `json:"checked_at"`
}

type AvailabilityCheckStats struct {
	Cached      int64      `json:"cached"`
	Uncached    int64      `json:"uncached"`
	LastChecked *time.Time `json:"last_checked"`
}

type SharedCacheStats struct {
	Checks      *AvailabilityCheckStats `json:"checks,omitempty"`
	Service     string                  `json:"service"`
	Cached      int64                   `json:"cached"`
	Uncached    int64                   `json:"uncached"`
	LastChecked time.Time               `json:"last_checked"`
}
type AIOResource struct {
	Generation  int64
	Key         string
	Service     string
	Account     string
	Hashes      []string
	CheckedAt   time.Time
	LastAttempt time.Time
	Retry       int
}
type AIOCleanup struct {
	Account string
	Hash    string
	ID      int64
	Failed  bool
}

// AIOMatchedByType counts identified torrents in the five metadata catalogs.
type AIOMatchedByType struct {
	Videos   int64 `json:"videos"`
	Games    int64 `json:"games"`
	Software int64 `json:"software"`
	Music    int64 `json:"music"`
	Books    int64 `json:"books"`
}

type AIOStatus struct {
	ProviderRetryAt        *time.Time       `json:"-"`
	RecoveryStartedAt      *time.Time       `json:"recovery_started_at"`
	AppliedThrough         *time.Time       `json:"applied_through"`
	MetadataDue            bool             `json:"-"`
	MatchingPolicyDue      bool             `json:"-"` // Saved thresholds are not applied yet.
	Works                  int64            `json:"works"`
	VideoWorks             int64            `json:"video_works"`
	VideoMovies            int64            `json:"-"` // Only calculated for the video statistics projection.
	Matched                int64            `json:"matched"`
	MatchedByType          AIOMatchedByType `json:"matched_by_type"`
	Ambiguous              int64            `json:"ambiguous"`
	Unmatched              int64            `json:"unmatched"`
	MatchingPending        int64            `json:"matching_pending"`
	CorrespondencesPending int64            `json:"correspondences_pending"`
	CorrespondenceGroups   int64            `json:"correspondence_groups"`
	CorrespondenceMembers  int64            `json:"correspondence_members"`
	CorrespondenceEnriched int64            `json:"correspondence_enriched"`
	Pending                int64            `json:"pending"`
	CleanupPending         int64            `json:"cleanup_pending"`
	CleanupFailed          int64            `json:"cleanup_failed"`
	LastSync               *time.Time       `json:"last_sync"`
	LastMatch              *time.Time       `json:"last_match"`
	ChangesThrough         *time.Time       `json:"changes_through"`
	InventoryDate          string           `json:"inventory_date"`
	SyncRetryAt            *time.Time       `json:"sync_retry_at"`
	SyncFailures           int              `json:"sync_failures"`
	SyncError              string           `json:"sync_error"`
}

type AIOAutomation struct {
	Updates            string     `json:"updates"`
	NextUpdate         *time.Time `json:"next_update"`
	Identification     string     `json:"identification"`
	NextIdentification *time.Time `json:"next_identification"`
}

// Diagnostics expose only source identity, title and the current decision.
// Download URLs, source credentials and raw fields are deliberately absent.
type AIOMatchDiagnostic struct {
	OccurrenceID string     `json:"occurrence_id"`
	ProviderID   string     `json:"provider_id"`
	SourceID     string     `json:"source_id"`
	Title        string     `json:"title"`
	Status       string     `json:"status"`
	Reason       string     `json:"reason"`
	IMDb         string     `json:"imdb"`
	WorkType     string     `json:"work_type,omitempty"`
	WorkTitle    string     `json:"work_title,omitempty"`
	WorkYears    []int      `json:"work_years,omitempty"`
	UpdatedAt    *time.Time `json:"updated_at"`
}
