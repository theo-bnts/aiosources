package aiosources

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/release"
	"github.com/theo-bnts/aiosources/internal/store"
)

func (s *videoSync) metadataGET(ctx context.Context, key, path string, out any) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", s.TMDBBase+"/"+path, nil)
	if err != nil {
		return false, outbound.ErrInvalidResponse
	}
	req.Header.Set("Authorization", "Bearer "+key)
	policy, err := s.DB.Runtime.RuntimeValues(ctx, "metadata_retries")
	if err != nil {
		return false, metadataStorageError(err)
	}
	client, err := s.prepareOutgoingClient(ctx, s.MetadataHTTP, "metadata_seconds", true)
	if err != nil {
		return false, metadataStorageError(err)
	}
	attempts := max(1, policy["request_attempts"])
	var retryErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if err := s.metadataRate.wait(ctx); err != nil {
			return false, err
		}
		res, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			return false, metadataTransportError(ctx, err)
		}
		if res.StatusCode == 404 {
			drainAndClose(res.Body)
			return false, nil
		}
		if res.StatusCode == 401 || res.StatusCode == 403 {
			drainAndClose(res.Body)
			return false, metadataHTTPError(res.StatusCode)
		}
		if res.StatusCode == 429 || res.StatusCode >= 500 {
			drainAndClose(res.Body)
			delay := time.Duration(policy["request_retry_seconds"]*(1<<attempt)) * time.Second
			delay = metadataRetryAfter(res.Header.Get("Retry-After"), delay, time.Now())
			retryErr = s.metadataResponseFailure(ctx, res.StatusCode, res.Header.Get("Retry-After"), delay)
			if errors.Is(retryErr, errMetadataStorage) || delay > time.Minute {
				return false, retryErr
			}
			if attempt == attempts-1 {
				break
			}
			if err := outbound.Wait(ctx, delay); err != nil {
				return false, err
			}
			continue
		}
		if res.StatusCode != 200 {
			drainAndClose(res.Body)
			return false, metadataHTTPError(res.StatusCode)
		}
		b, err := io.ReadAll(io.LimitReader(res.Body, (8<<20)+1))
		res.Body.Close()
		if err != nil {
			return false, metadataTransportError(ctx, err)
		}
		if len(b) > 8<<20 {
			return false, outbound.ErrInvalidResponse
		}
		if json.Unmarshal(b, out) != nil {
			return false, outbound.ErrInvalidResponse
		}
		return true, nil
	}
	return false, retryErr
}

type tmdbSeason struct {
	Number *int   `json:"season_number"`
	Date   string `json:"air_date"`
}
type tmdbSeasonDetails struct {
	Number   *int   `json:"season_number"`
	Date     string `json:"air_date"`
	Episodes []struct {
		Season  *int   `json:"season_number"`
		Episode *int   `json:"episode_number"`
		Date    string `json:"air_date"`
	} `json:"episodes"`
}
type tmdbDetails struct {
	Images *struct {
		Posters []struct {
			Language string  `json:"iso_639_1"`
			Path     string  `json:"file_path"`
			Score    float64 `json:"vote_average"`
			Votes    int     `json:"vote_count"`
		} `json:"posters"`
	} `json:"images"`
	Poster           string `json:"poster_path"`
	Adult            *bool  `json:"adult"`
	ID               int64  `json:"id"`
	Title            string `json:"title"`
	OriginalTitle    string `json:"original_title"`
	OriginalLanguage string `json:"original_language"`
	Name             string `json:"name"`
	OriginalName     string `json:"original_name"`
	Date             string `json:"release_date"`
	AirDate          string `json:"first_air_date"`
	IMDb             string `json:"imdb_id"`
	External         *struct {
		IMDb string `json:"imdb_id"`
		TVDB *int64 `json:"tvdb_id"`
	} `json:"external_ids"`
	Alternatives *struct {
		Titles []struct {
			Title string `json:"title"`
		} `json:"titles"`
		Results []struct {
			Title string `json:"title"`
		} `json:"results"`
	} `json:"alternative_titles"`
	Translations *struct {
		Items []struct {
			Language string                       `json:"iso_639_1"`
			Data     struct{ Title, Name string } `json:"data"`
		} `json:"translations"`
	} `json:"translations"`
	Releases *struct {
		Results []struct {
			Dates []struct {
				Date string `json:"release_date"`
			} `json:"release_dates"`
		} `json:"results"`
	} `json:"release_dates"`
	Seasons []tmdbSeason `json:"seasons"`
}

func yearOf(s string) int {
	if len(s) < 10 {
		return 0
	}
	if _, err := time.Parse("2006-01-02", s[:10]); err != nil {
		return 0
	}
	n, _ := strconv.Atoi(s[:4])
	if n < 1800 || n > 2200 {
		return 0
	}
	return n
}
func decodeWork(typ, id string, b []byte) (model.AIOWork, error) {
	var d tmdbDetails
	w := model.AIOWork{Type: typ, TMDB: id, SeasonYears: map[int]int{}, EpisodeYears: map[string]int{}, Years: []int{}}
	if json.Unmarshal(b, &d) != nil || itoa64(d.ID) != id || d.Adult == nil || d.External == nil || d.Alternatives == nil || d.Translations == nil || d.Translations.Items == nil {
		return w, outbound.ErrInvalidResponse
	}
	w.Adult = *d.Adult
	w.PosterPath = d.Poster
	w.LocalizedPosters = map[string]string{}
	if d.Images != nil {
		type rating struct {
			score float64
			votes int
		}
		ratings := map[string]rating{}
		for _, poster := range d.Images.Posters {
			lang := NormalizeLanguage(poster.Language)
			if lang == "" || model.CoverURL(typ, poster.Path, 0) == "" {
				continue
			}
			previous, found := ratings[lang]
			if !found || poster.Score > previous.score || poster.Score == previous.score && poster.Votes > previous.votes {
				w.LocalizedPosters[lang] = poster.Path
				ratings[lang] = rating{poster.Score, poster.Votes}
			}
		}
	}
	primary := d.Title
	date := d.Date
	original := d.OriginalTitle
	if typ == "tv" {
		primary = d.Name
		date = d.AirDate
		original = d.OriginalName
		if d.Seasons == nil || d.Alternatives.Results == nil {
			return w, outbound.ErrInvalidResponse
		}
	} else if d.Releases == nil || d.Releases.Results == nil || d.Alternatives.Titles == nil {
		return w, outbound.ErrInvalidResponse
	}
	if strings.TrimSpace(primary) == "" {
		return w, outbound.ErrInvalidResponse
	}
	w.LocalizedTitles = map[string]string{"en": primary}
	w.OriginalLanguage = release.NormalizeOriginalLanguage(d.OriginalLanguage)
	if lang := NormalizeLanguage(d.OriginalLanguage); lang != "" && release.Normalize(original) != "" {
		w.LocalizedTitles[lang] = original
	}
	titles := []string{primary, original}
	for _, a := range d.Alternatives.Titles {
		titles = append(titles, a.Title)
	}
	for _, a := range d.Alternatives.Results {
		titles = append(titles, a.Title)
	}
	for _, a := range d.Translations.Items {
		titles = append(titles, a.Data.Title, a.Data.Name)
		if lang := NormalizeLanguage(a.Language); lang != "" {
			title := a.Data.Title
			if typ == "tv" {
				title = a.Data.Name
			}
			if release.Normalize(title) != "" {
				w.LocalizedTitles[lang] = title
			}
		}
	}
	seen := map[string]bool{}
	for _, t := range titles {
		if t != "" && !seen[t] && release.Normalize(t) != "" {
			seen[t] = true
			w.Titles = append(w.Titles, t)
		}
	}
	if y := yearOf(date); y > 0 {
		w.Years = append(w.Years, y)
	}
	if typ == "movie" {
		for _, country := range d.Releases.Results {
			for _, release := range country.Dates {
				if y := yearOf(release.Date); y > 0 && !slices.Contains(w.Years, y) {
					w.Years = append(w.Years, y)
				}
			}
		}
	}
	w.IMDb = model.CanonicalIMDb(d.External.IMDb)
	if w.IMDb == "" {
		w.IMDb = model.CanonicalIMDb(d.IMDb)
	}
	if w.IMDb != "" && !regexpIMDb.MatchString(w.IMDb) {
		return w, outbound.ErrInvalidResponse
	}
	if d.External.TVDB != nil && *d.External.TVDB > 0 {
		w.TVDB = itoa64(*d.External.TVDB)
	}
	knownSeasons := map[int]bool{}
	for _, season := range d.Seasons {
		if season.Number == nil || *season.Number < 0 || *season.Number > 2147483647 || knownSeasons[*season.Number] {
			return w, outbound.ErrInvalidResponse
		}
		knownSeasons[*season.Number] = true
		if y := yearOf(season.Date); y > 0 {
			w.SeasonYears[*season.Number] = y
		}
	}
	return w, nil
}
func validTMDBID(id string) bool {
	n, err := strconv.ParseInt(id, 10, 64)
	return err == nil && n > 0 && strconv.FormatInt(n, 10) == id
}

func (s *videoSync) loadDetails(ctx context.Context, key string, j store.AIOJob) (*store.AIOMetadataPublication, error) {
	if (j.Type != "movie" && j.Type != "tv") || !validTMDBID(j.ID) {
		return nil, outbound.ErrInvalidResponse
	}
	appendFields := "external_ids,alternative_titles,translations,images"
	if j.Type == "movie" {
		appendFields += ",release_dates"
	}
	q := url.Values{"append_to_response": {appendFields}}
	var body json.RawMessage
	found, err := s.metadataGET(ctx, key, j.Type+"/"+j.ID+"?"+q.Encode(), &body)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}
	work, err := decodeWork(j.Type, j.ID, body)
	if err != nil {
		return nil, err
	}
	if j.Type == "tv" {
		seasons, err := s.DB.Metadata.Videos.AIORequestedSeasons(ctx, j.ID, work.IMDb, work.TVDB)
		if err != nil {
			return nil, metadataStorageError(err)
		}
		// A malformed source season must not make the entire series retry
		// forever. Only seasons listed in the complete series response exist.
		var details tmdbDetails
		_ = json.Unmarshal(body, &details)
		known := map[int]bool{}
		for _, season := range details.Seasons {
			if season.Number != nil {
				known[*season.Number] = true
			}
		}
		requested := []int{}
		for _, season := range seasons {
			if known[season] {
				requested = append(requested, season)
			}
		}
		if err := s.loadSeasons(ctx, key, &work, requested); err != nil {
			return nil, err
		}
	}
	normalized := make([]string, len(work.Titles))
	for i, t := range work.Titles {
		normalized[i] = release.Normalize(t)
	}
	return &store.AIOMetadataPublication{Work: work, Normalized: normalized, Job: &j}, nil
}

func (s *videoSync) loadSeasons(ctx context.Context, key string, work *model.AIOWork, seasons []int) error {
	if !validTMDBID(work.TMDB) {
		return outbound.ErrInvalidResponse
	}
	for start := 0; start < len(seasons); start += 20 {
		chunk := seasons[start:min(start+20, len(seasons))]
		responses := map[int]tmdbSeasonDetails{}
		if len(chunk) == 1 {
			var data tmdbSeasonDetails
			found, err := s.metadataGET(ctx, key, "tv/"+work.TMDB+"/season/"+strconv.Itoa(chunk[0]), &data)
			if err != nil {
				return err
			}
			if !found {
				return outbound.ErrInvalidResponse
			}
			responses[chunk[0]] = data
		} else {
			fields := make([]string, len(chunk))
			for i, season := range chunk {
				fields[i] = "season/" + strconv.Itoa(season)
			}
			var data map[string]json.RawMessage
			q := url.Values{"append_to_response": {strings.Join(fields, ",")}}
			found, err := s.metadataGET(ctx, key, "tv/"+work.TMDB+"?"+q.Encode(), &data)
			if err != nil {
				return err
			}
			var id int64
			if !found || json.Unmarshal(data["id"], &id) != nil || itoa64(id) != work.TMDB {
				return outbound.ErrInvalidResponse
			}
			for i, season := range chunk {
				var detail tmdbSeasonDetails
				if json.Unmarshal(data[fields[i]], &detail) != nil {
					return outbound.ErrInvalidResponse
				}
				responses[season] = detail
			}
		}
		for _, season := range chunk {
			data := responses[season]
			if data.Number == nil || *data.Number != season || data.Episodes == nil {
				return outbound.ErrInvalidResponse
			}
			if y := yearOf(data.Date); y > 0 {
				work.SeasonYears[season] = y
			}
			for _, episode := range data.Episodes {
				if episode.Season == nil || *episode.Season != season || episode.Episode == nil || *episode.Episode < 0 {
					return outbound.ErrInvalidResponse
				}
				if y := yearOf(episode.Date); y > 0 {
					work.EpisodeYears[model.EpisodeKey(season, *episode.Episode)] = y
				}
			}
		}
	}
	return nil
}

func (s *videoSync) details(ctx context.Context, key string, job store.AIOJob) (bool, error) {
	publication, err := s.loadDetails(ctx, key, job)
	if err != nil {
		return false, err
	}
	if publication == nil {
		err = s.DB.Metadata.Videos.DeleteAIOMetadataJob(ctx, job)
	} else {
		err = s.DB.Metadata.Videos.SaveAIOMetadataBatch(ctx, []store.AIOMetadataPublication{*publication})
	}
	if err != nil {
		return false, metadataStorageError(err)
	}
	return true, nil
}
