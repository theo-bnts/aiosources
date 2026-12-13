package model

import "slices"

// Trending periods match the rolling windows exposed in the Trending view.
const (
	TrendingPeriodDay     = "day"
	TrendingPeriodWeek    = "week"
	TrendingPeriodMonth   = "month"
	TrendingPeriodQuarter = "quarter"
	TrendingPeriodYear    = "year"

	DefaultTrendingPeriod = TrendingPeriodWeek
	DefaultTrendingLimit  = 20
	MaxTrendingLimit      = 100
)

var trendingPeriodDays = map[string]int{
	TrendingPeriodDay:     1,
	TrendingPeriodWeek:    7,
	TrendingPeriodMonth:   30,
	TrendingPeriodQuarter: 90,
	TrendingPeriodYear:    365,
}

// TrendingCategories defines the canonical top-to-bottom category order.
var TrendingCategories = []string{"videos", "games", "software", "music", "books"}

func ValidTrendingCategory(id string) bool {
	return slices.Contains(TrendingCategories, id)
}

func TrendingPeriodDays(period string) (int, bool) {
	days, ok := trendingPeriodDays[period]
	return days, ok
}

type CatalogTrendingOptions struct {
	Period   string
	Language string
	Limit    int
	Category string
}

type CatalogTrending struct {
	Period     string                    `json:"period"`
	Categories []CatalogTrendingCategory `json:"categories"`
}

type CatalogTrendingCategory struct {
	ID    string                `json:"id"`
	Items []CatalogTrendingItem `json:"items"`
}

// CatalogTrendingItem contains only identified public metadata and the matched
// torrent metrics within the requested period. TV series are ranked by average
// torrents per active episode (or per active season for season-pack-only titles)
// within the selected window. No source identities or payloads cross this
// boundary.
type CatalogTrendingItem struct {
	ID                 int64    `json:"id"`
	Type               string   `json:"type"`
	Title              string   `json:"title"`
	Years              []int    `json:"years"`
	Cover              string   `json:"cover,omitempty"`
	Torrents           int64    `json:"torrents"`
	Episodes           int64    `json:"episodes,omitempty"`
	Seasons            int64    `json:"seasons,omitempty"`
	TorrentsPerEpisode float64  `json:"torrents_per_episode,omitempty"`
	TorrentsPerSeason  float64  `json:"torrents_per_season,omitempty"`
	Artists            []string `json:"artists,omitempty"`
	Authors            []string `json:"authors,omitempty"`
	Vendor             string   `json:"vendor,omitempty"`
	MusicType          string   `json:"music_type,omitempty"`
}
