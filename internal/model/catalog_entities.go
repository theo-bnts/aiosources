package model

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const CatalogEntitiesHeader = "X-AIOSources-Catalog-Entities"
const CatalogDetailsHeader = "X-AIOSources-Catalog-Details"
const CatalogAvailabilityServicesHeader = "X-AIOSources-Catalog-Availability-Services"

// CatalogCacheServices returns a fresh copy of the debrid services whose cache
// proofs are account-independent and safe to share between instances.
func CatalogCacheServices() []string {
	return []string{"alldebrid", "debridlink", "premiumize", "torbox"}
}

// CatalogTorrentsPtr allocates a pointer for explicit Torrents settings.
func CatalogTorrentsPtr(enabled bool) *bool {
	return &enabled
}

// Both sides opt in. These are data permissions, never account configuration.
type CatalogEntities struct {
	Torrents             *bool    `json:"torrents,omitempty"`
	Metadata             bool     `json:"metadata,omitempty"`
	Availability         bool     `json:"availability,omitempty"`
	AvailabilityServices []string `json:"availability_services,omitempty"`
	Identifiers          bool     `json:"identifiers,omitempty"`
	Languages            bool     `json:"languages,omitempty"`
	Technical            bool     `json:"technical,omitempty"`
	Files                bool     `json:"files,omitempty"`
}

func (e CatalogEntities) IncludesTorrents() bool {
	return e.Torrents == nil || *e.Torrents
}
func (e CatalogEntities) HasAny() bool {
	return e.IncludesTorrents() || e.Metadata || e.Availability
}
func (e CatalogEntities) HasAuxiliary() bool {
	return e.Metadata || e.Availability || e.HasTorrentDetails()
}
func (e CatalogEntities) UsesV4() bool {
	return !e.IncludesTorrents() || len(e.AvailabilityServices) > 0
}
func (e CatalogEntities) HasTorrentDetails() bool {
	return e.IncludesTorrents() && (e.Identifiers || e.Languages || e.Technical || e.Files)
}
func (e CatalogEntities) TorrentDetails() CatalogEntities {
	if !e.IncludesTorrents() {
		return CatalogEntities{}
	}
	return CatalogEntities{Identifiers: e.Identifiers, Languages: e.Languages, Technical: e.Technical, Files: e.Files}
}
func (e CatalogEntities) Empty() bool {
	return e.IncludesTorrents() && !e.Metadata && !e.Availability && len(e.AvailabilityServices) == 0 && !e.Identifiers && !e.Languages && !e.Technical && !e.Files
}
func (e CatalogEntities) Valid() bool {
	if !e.HasAny() {
		return false
	}
	if !e.IncludesTorrents() && (e.Identifiers || e.Languages || e.Technical || e.Files) {
		return false
	}
	if !e.Availability && len(e.AvailabilityServices) > 0 {
		return false
	}
	seen := make(map[string]bool, len(e.AvailabilityServices))
	for _, service := range e.AvailabilityServices {
		if !CatalogCacheService(service) || seen[service] {
			return false
		}
		seen[service] = true
	}
	return true
}
func (e CatalogEntities) Normalize() CatalogEntities {
	out := CatalogEntities{
		Metadata:     e.Metadata,
		Availability: e.Availability,
	}
	if !e.IncludesTorrents() {
		out.Torrents = CatalogTorrentsPtr(false)
	} else {
		out.Identifiers = e.Identifiers
		out.Languages = e.Languages
		out.Technical = e.Technical
		out.Files = e.Files
	}
	if out.Availability && len(e.AvailabilityServices) > 0 {
		for _, service := range CatalogCacheServices() {
			if slices.Contains(e.AvailabilityServices, service) {
				out.AvailabilityServices = append(out.AvailabilityServices, service)
			}
		}
	}
	return out
}
func (e CatalogEntities) Equal(other CatalogEntities) bool {
	a, b := e.Normalize(), other.Normalize()
	return a.IncludesTorrents() == b.IncludesTorrents() &&
		a.Metadata == b.Metadata &&
		a.Availability == b.Availability &&
		slices.Equal(a.AvailabilityServices, b.AvailabilityServices) &&
		a.Identifiers == b.Identifiers &&
		a.Languages == b.Languages &&
		a.Technical == b.Technical &&
		a.Files == b.Files
}
func (e CatalogEntities) AllowsAvailabilityService(service string) bool {
	return e.Availability && CatalogCacheService(service) &&
		(len(e.AvailabilityServices) == 0 || slices.Contains(e.AvailabilityServices, service))
}
func (e CatalogEntities) Header() string {
	var names []string
	if !e.IncludesTorrents() {
		names = append(names, "no_torrents")
	}
	if e.Metadata {
		names = append(names, "metadata")
	}
	if e.Availability {
		names = append(names, "availability")
	}
	return strings.Join(names, ",")
}
func (e CatalogEntities) AvailabilityServicesHeader() string {
	if !e.Availability || len(e.AvailabilityServices) == 0 {
		return ""
	}
	return strings.Join(e.Normalize().AvailabilityServices, ",")
}
func ParseCatalogEntities(value string) (CatalogEntities, bool) {
	var e CatalogEntities
	if len(value) > 64 {
		return e, false
	}
	if value == "" {
		return e, true
	}
	noTorrents := false
	for _, name := range strings.Split(value, ",") {
		switch strings.TrimSpace(name) {
		case "no_torrents":
			if noTorrents {
				return CatalogEntities{}, false
			}
			noTorrents = true
			e.Torrents = CatalogTorrentsPtr(false)
		case "metadata":
			if e.Metadata {
				return CatalogEntities{}, false
			}
			e.Metadata = true
		case "availability":
			if e.Availability {
				return CatalogEntities{}, false
			}
			e.Availability = true
		default:
			return CatalogEntities{}, false
		}
	}
	return e, true
}
func ParseCatalogAvailabilityServices(value string) ([]string, bool) {
	if len(value) > 128 {
		return nil, false
	}
	if value == "" {
		return nil, true
	}
	seen := map[string]bool{}
	for _, raw := range strings.Split(value, ",") {
		name := strings.TrimSpace(raw)
		if !CatalogCacheService(name) || seen[name] {
			return nil, false
		}
		seen[name] = true
	}
	out := make([]string, 0, len(seen))
	for _, service := range CatalogCacheServices() {
		if seen[service] {
			out = append(out, service)
		}
	}
	return out, true
}
func (e CatalogEntities) Intersect(other CatalogEntities) CatalogEntities {
	a, b := e.Normalize(), other.Normalize()
	torrents := a.IncludesTorrents() && b.IncludesTorrents()
	out := CatalogEntities{
		Metadata:     a.Metadata && b.Metadata,
		Availability: a.Availability && b.Availability,
	}
	if !torrents {
		out.Torrents = CatalogTorrentsPtr(false)
	} else {
		out.Identifiers = a.Identifiers && b.Identifiers
		out.Languages = a.Languages && b.Languages
		out.Technical = a.Technical && b.Technical
		out.Files = a.Files && b.Files
	}
	if out.Availability {
		switch {
		case len(a.AvailabilityServices) == 0 && len(b.AvailabilityServices) == 0:
		case len(a.AvailabilityServices) == 0:
			out.AvailabilityServices = slices.Clone(b.AvailabilityServices)
		case len(b.AvailabilityServices) == 0:
			out.AvailabilityServices = slices.Clone(a.AvailabilityServices)
		default:
			for _, service := range CatalogCacheServices() {
				if slices.Contains(a.AvailabilityServices, service) && slices.Contains(b.AvailabilityServices, service) {
					out.AvailabilityServices = append(out.AvailabilityServices, service)
				}
			}
			if len(out.AvailabilityServices) == 0 {
				out.Availability = false
			}
		}
	}
	return out
}

// No local database IDs, match decisions, normalized aliases or remote URLs.
type CatalogMetadata struct {
	PosterPath       string            `json:"poster_path,omitempty"`
	LocalizedPosters map[string]string `json:"localized_posters,omitempty"`
	OriginalLanguage string            `json:"original_language,omitempty"`
	Type             string            `json:"type"`
	TMDB             string            `json:"tmdb"`
	IMDb             string            `json:"imdb,omitempty"`
	TVDB             string            `json:"tvdb,omitempty"`
	Adult            bool              `json:"adult"`
	Titles           []string          `json:"titles"`
	DisplayTitle     string            `json:"display_title"`
	LocalizedTitles  map[string]string `json:"localized_titles,omitempty"`
	Years            []int             `json:"years"`
	SeasonYears      map[int]int       `json:"season_years,omitempty"`
	EpisodeYears     map[string]int    `json:"episode_years,omitempty"`
	UpdatedAt        time.Time         `json:"updated_at"`
}

// CatalogWork leaves out the seasons and episodes that the shared format cannot
// carry, such as seasons named after a year, so the rest is still shared.
func CatalogWork(w AIOWork, updated time.Time) CatalogMetadata {
	seasons, episodes := maps.Clone(w.SeasonYears), maps.Clone(w.EpisodeYears)
	maps.DeleteFunc(seasons, func(season, year int) bool { return !validCatalogSeason(season, year) })
	maps.DeleteFunc(episodes, func(key string, year int) bool { return !validCatalogEpisode(key, year) })
	return CatalogMetadata{PosterPath: w.PosterPath, LocalizedPosters: w.LocalizedPosters, OriginalLanguage: w.OriginalLanguage, Type: w.Type, TMDB: w.TMDB, IMDb: w.IMDb, TVDB: w.TVDB, Adult: w.Adult, Titles: w.Titles,
		DisplayTitle: w.DisplayTitle, LocalizedTitles: w.LocalizedTitles, Years: w.Years, SeasonYears: seasons, EpisodeYears: episodes, UpdatedAt: updated}
}
func (m CatalogMetadata) Work() AIOWork {
	return AIOWork{PosterPath: m.PosterPath, LocalizedPosters: m.LocalizedPosters, OriginalLanguage: m.OriginalLanguage, Type: m.Type, TMDB: m.TMDB, IMDb: m.IMDb, TVDB: m.TVDB, Adult: m.Adult, Titles: m.Titles, DisplayTitle: m.DisplayTitle,
		LocalizedTitles: m.LocalizedTitles, Years: m.Years, SeasonYears: m.SeasonYears, EpisodeYears: m.EpisodeYears}
}

type CatalogCacheObservation struct {
	Service   string    `json:"service"`
	Hash      string    `json:"hash"`
	CheckedAt time.Time `json:"checked_at"`
	Files     []AIOFile `json:"files"`
}

type CatalogSupplement struct {
	Metadata     []CatalogMetadata         `json:"metadata,omitempty"`
	Availability []CatalogCacheObservation `json:"availability,omitempty"`
	Torrents     []CatalogTorrentDetails   `json:"torrents,omitempty"`
}

var catalogNumber = regexp.MustCompile(`^[1-9][0-9]{0,11}$`)
var catalogIMDb = regexp.MustCompile(`^tt[0-9]{7,12}$`)
var catalogLanguage = regexp.MustCompile(`^[a-z]{2,3}(?:-[A-Za-z0-9]{2,8})?$`)
var catalogHash = regexp.MustCompile(`^[0-9a-f]{40}$`)

func catalogLabel(s string, maximum int) bool {
	return strings.TrimSpace(s) != "" && len(s) <= maximum && utf8.ValidString(s) && !strings.ContainsAny(s, "\x00\r\n") && !strings.Contains(s, "://")
}
func catalogTime(t, now time.Time) bool {
	return !t.IsZero() && t.Year() >= 1970 && !t.After(now.Add(time.Minute))
}

// LimitDates brings dates from a peer whose clock runs ahead back to local
// time, so that its observations never look newer than local ones. A date more
// than a day ahead proves nothing about its age and is left for Valid to refuse.
func (s *CatalogSupplement) LimitDates(now time.Time) {
	limit := func(t *time.Time) {
		if t.After(now) && !t.After(now.Add(24*time.Hour)) {
			*t = now
		}
	}
	for i := range s.Metadata {
		limit(&s.Metadata[i].UpdatedAt)
	}
	for i := range s.Availability {
		limit(&s.Availability[i].CheckedAt)
	}
}

func validCatalogYear(year int) bool { return year >= 1800 && year <= 2200 }
func validCatalogSeason(season, year int) bool {
	return season >= 0 && season <= 1000 && validCatalogYear(year)
}
func validCatalogEpisode(key string, year int) bool {
	season, episode, _ := strings.Cut(key, ":")
	s, e1 := strconv.Atoi(season)
	e, e2 := strconv.Atoi(episode)
	return e1 == nil && e2 == nil && validCatalogSeason(s, year) && e >= 1 && e <= 10000 && key == strconv.Itoa(s)+":"+strconv.Itoa(e)
}

// Fail a malformed page atomically; do not quietly turn a partial proof into a
// successful import. Size limits also apply when callers bypass the connector.
func (m CatalogMetadata) Valid(now time.Time) bool {
	if (m.Type != "movie" && m.Type != "tv") || !catalogNumber.MatchString(m.TMDB) ||
		(m.IMDb != "" && !catalogIMDb.MatchString(m.IMDb)) || (m.TVDB != "" && !catalogNumber.MatchString(m.TVDB)) ||
		(m.OriginalLanguage != "" && !catalogLanguage.MatchString(m.OriginalLanguage)) ||
		!catalogTime(m.UpdatedAt, now) || !catalogLabel(m.DisplayTitle, 1024) || len(m.Titles) < 1 || len(m.Titles) > 256 || len(m.LocalizedTitles) > 256 || len(m.LocalizedPosters) > 256 || (m.PosterPath != "" && !tmdbPoster.MatchString(m.PosterPath)) || len(m.Years) > 100 || len(m.SeasonYears) > 1000 || len(m.EpisodeYears) > 10000 {
		return false
	}
	for _, t := range m.Titles {
		if !catalogLabel(t, 1024) {
			return false
		}
	}
	for locale, t := range m.LocalizedTitles {
		if !catalogLanguage.MatchString(locale) || !catalogLabel(t, 1024) {
			return false
		}
	}
	for locale, path := range m.LocalizedPosters {
		if !catalogLanguage.MatchString(locale) || !tmdbPoster.MatchString(path) {
			return false
		}
	}
	for _, year := range m.Years {
		if !validCatalogYear(year) {
			return false
		}
	}
	if m.Type == "movie" && (len(m.SeasonYears) > 0 || len(m.EpisodeYears) > 0) {
		return false
	}
	for season, year := range m.SeasonYears {
		if !validCatalogSeason(season, year) {
			return false
		}
	}
	for key, year := range m.EpisodeYears {
		if !validCatalogEpisode(key, year) {
			return false
		}
	}
	b, err := json.Marshal(m)
	return err == nil && len(b) <= 512*1024
}

// These providers expose independently reusable hash/file cache proofs. Account
// libraries (notably Real-Debrid and Deepbrid) are deliberately excluded.
func CatalogCacheService(service string) bool {
	return slices.Contains(CatalogCacheServices(), service)
}
func (a CatalogCacheObservation) Valid(now time.Time) bool {
	if !CatalogCacheService(a.Service) || !catalogHash.MatchString(a.Hash) || !catalogTime(a.CheckedAt, now) || len(a.Files) < 1 || len(a.Files) > 10000 {
		return false
	}
	seen := map[string]bool{}
	for _, f := range a.Files {
		if !catalogLabel(f.Path, 4096) || f.Size < 0 || f.ID != 0 || f.Link != "" || seen[f.Path] || strings.ContainsAny(f.Path, "\\?#") || strings.HasPrefix(f.Path, "/") {
			return false
		}
		for _, part := range strings.Split(f.Path, "/") {
			if part == "" || part == "." || part == ".." {
				return false
			}
		}
		for _, r := range f.Path {
			if unicode.IsControl(r) {
				return false
			}
		}
		seen[f.Path] = true
	}
	b, err := json.Marshal(a)
	return err == nil && len(b) <= 512*1024
}

func (s CatalogSupplement) Valid(permissions CatalogEntities, protocol int, now time.Time) bool {
	if (!permissions.Metadata && len(s.Metadata) > 0) || (!permissions.Availability && len(s.Availability) > 0) || len(s.Metadata)+len(s.Availability)+len(s.Torrents) > 100 {
		return false
	}
	seen := map[string]bool{}
	for _, m := range s.Metadata {
		key := m.Type + ":" + m.TMDB
		if seen[key] || !m.Valid(now) {
			return false
		}
		seen[key] = true
	}
	for _, a := range s.Availability {
		key := a.Service + ":" + a.Hash
		if seen[key] || !permissions.AllowsAvailabilityService(a.Service) || !a.Valid(now) {
			return false
		}
		seen[key] = true
	}
	for _, t := range s.Torrents {
		key := "torrent:" + t.ID
		if seen[key] || !t.Valid(permissions, protocol) {
			return false
		}
		seen[key] = true
	}
	data, err := json.Marshal(s)
	return err == nil && len(data) <= 7<<20
}
