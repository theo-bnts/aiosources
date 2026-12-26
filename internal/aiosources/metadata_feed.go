package aiosources

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/outbound"
)

func (s *videoSync) inventory(ctx context.Context, typ, date string) error {
	prefix := "movie"
	if typ == "tv" {
		prefix = "tv_series"
	}
	parsed, err := time.Parse("2006-01-02", date)
	if err != nil {
		return err
	}
	u := s.ExportBase + "/" + prefix + "_ids_" + parsed.Format("01_02_2006") + ".json.gz"
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return err
	}
	// Inventory files contain the entire TMDB catalog. Download to a bounded
	// temporary file before importing: http.Client.Timeout must not include
	// PostgreSQL batch processing, which can take minutes on a small container.
	client, err := s.prepareOutgoingClient(ctx, s.MetadataHTTP, "inventory_seconds", false)
	if err != nil {
		return metadataStorageError(err)
	}
	res, err := client.Do(req)
	if err != nil {
		return metadataTransportError(ctx, err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return s.metadataResponseFailure(ctx, res.StatusCode, res.Header.Get("Retry-After"), time.Minute)
	}
	file, err := os.CreateTemp("", "aiosources-tmdb-*.json.gz")
	if err != nil {
		return errMetadataStorage
	}
	defer os.Remove(file.Name())
	defer file.Close()
	size, err := io.Copy(file, io.LimitReader(res.Body, (512<<20)+1))
	if err != nil {
		if fileErr := new(os.PathError); errors.As(err, &fileErr) {
			return errMetadataStorage
		}
		return metadataTransportError(ctx, err)
	}
	res.Body.Close()
	if size > 512<<20 {
		return outbound.ErrInvalidResponse
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return errMetadataStorage
	}
	reader, err := gzip.NewReader(file)
	if err != nil {
		return outbound.ErrInvalidResponse
	}
	defer reader.Close()
	decompressed := &io.LimitedReader{R: reader, N: (2 << 30) + 1}
	scan := bufio.NewScanner(decompressed)
	scan.Buffer(make([]byte, 8192), 1<<20)
	batch := []string{}
	count := 0
	for scan.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var row struct {
			ID int64 `json:"id"`
		}
		if json.Unmarshal(scan.Bytes(), &row) != nil || row.ID <= 0 {
			return outbound.ErrInvalidResponse
		}
		batch = append(batch, itoa64(row.ID))
		count++
		if len(batch) == 1000 {
			if err = s.DB.Metadata.Videos.QueueAIOInventory(ctx, typ, batch, date); err != nil {
				return metadataStorageError(err)
			}
			batch = batch[:0]
		}
	}
	if err = scan.Err(); err != nil {
		return outbound.ErrInvalidResponse
	}
	if count == 0 || decompressed.N == 0 {
		return outbound.ErrInvalidResponse
	}
	return metadataStorageError(s.DB.Metadata.Videos.QueueAIOInventory(ctx, typ, batch, date))
}
func utcDay(at time.Time) time.Time {
	u := at.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

func feedFailureDrainWindow(syncMinutes int) time.Duration {
	return min(time.Duration(max(1, syncMinutes))*time.Minute, 15*time.Minute)
}

func isBlockingMetadataError(ctx context.Context, err error) bool {
	var provider *metadataError
	return ctx.Err() != nil || errors.Is(err, outbound.ErrAuth) || errors.Is(err, errMetadataStorage) || errors.As(err, &provider) && provider.retryAt.After(time.Now())
}

func (s *videoSync) queueMetadataIDs(ctx context.Context, typ string, day, through time.Time, closed bool, ids []string) error {
	for start := 0; start < len(ids); start += 1000 {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch := ids[start:min(start+1000, len(ids))]
		if err := s.DB.Metadata.Videos.QueueAIOMetadataChanges(ctx, typ, day, through, closed, batch); err != nil {
			return metadataStorageError(err)
		}
	}
	return nil
}

type tmdbChangeDayResult struct {
	ids        []string
	consistent bool
	firstPages int
	minPages   int
	maxPages   int
}

// TMDB's changes gateway caches individual pages for 24h+ and can reflect late
// updates after UTC midnight, so recently closed UTC days legitimately serve
// mixed total_pages until cached entries expire. Keep queuing valid IDs without
// advancing changes_through during this settling window, and fail only if an
// older closed day keeps shifting.
const tmdbChangeSettlingWindow = 72 * time.Hour

func (s *videoSync) readChangeDay(ctx context.Context, key, typ, day string, allowSkew bool) (tmdbChangeDayResult, error) {
	result := tmdbChangeDayResult{firstPages: -1, consistent: true}
	seenPages := map[[sha256.Size]byte]bool{}
	seenIDs := map[string]bool{}
	for page := 1; page <= 10000; page++ {
		q := url.Values{"start_date": {day}, "end_date": {day}, "page": {strconv.Itoa(page)}}
		var out struct {
			Page    int  `json:"page"`
			Pages   *int `json:"total_pages"`
			Results []struct {
				ID int64 `json:"id"`
			} `json:"results"`
		}
		found, err := s.metadataGET(ctx, key, typ+"/changes?"+q.Encode(), &out)
		if err != nil {
			return tmdbChangeDayResult{}, err
		}
		if !found || out.Page != page || out.Pages == nil || *out.Pages < 0 || *out.Pages > 10000 || out.Results == nil {
			return tmdbChangeDayResult{}, outbound.ErrInvalidResponse
		}
		pages := *out.Pages
		if result.firstPages == -1 {
			result.firstPages, result.minPages, result.maxPages = pages, pages, pages
		} else if pages != result.firstPages {
			// Older closed days must paginate from a single consistent
			// total_pages. The current UTC day and recently closed days can
			// serve per-page cache snapshots with different total_pages; collect
			// all valid IDs without advancing the freshness checkpoint until a
			// consistent pass completes.
			if pages == 0 || !allowSkew {
				return tmdbChangeDayResult{}, outbound.ErrInvalidResponse
			}
			result.consistent = false
			result.minPages = min(result.minPages, pages)
			result.maxPages = max(result.maxPages, pages)
		}
		if pages == 0 {
			if len(out.Results) != 0 {
				return tmdbChangeDayResult{}, outbound.ErrInvalidResponse
			}
			break
		}
		if page > pages {
			if len(out.Results) != 0 {
				return tmdbChangeDayResult{}, outbound.ErrInvalidResponse
			}
			break
		}
		if pages > 1 && len(out.Results) == 0 {
			return tmdbChangeDayResult{}, outbound.ErrInvalidResponse
		}
		pageIDs := make([]string, 0, len(out.Results))
		for _, r := range out.Results {
			if r.ID <= 0 {
				return tmdbChangeDayResult{}, outbound.ErrInvalidResponse
			}
			id := itoa64(r.ID)
			pageIDs = append(pageIDs, id)
			if !seenIDs[id] {
				seenIDs[id] = true
				result.ids = append(result.ids, id)
			}
		}
		if len(pageIDs) > 0 {
			slices.Sort(pageIDs)
			fingerprint := sha256.Sum256([]byte(strings.Join(pageIDs, ",")))
			if seenPages[fingerprint] {
				return tmdbChangeDayResult{}, outbound.ErrInvalidResponse
			}
			seenPages[fingerprint] = true
		}
		if page >= result.maxPages {
			break
		}
	}
	return result, nil
}

func (s *videoSync) syncChanges(ctx context.Context, key string, start, end time.Time) (time.Time, error) {
	start = start.UTC()
	end = end.UTC()
	checkpoint := start
	startDay := utcDay(start)
	endDay := utcDay(end)
	if endDay.Before(startDay) {
		startDay = endDay
	}
	canAdvance := true
	for day := startDay; !day.After(endDay); day = day.AddDate(0, 0, 1) {
		liveDay := day.Equal(endDay)
		allowSkew := liveDay || end.Before(day.AddDate(0, 0, 1).Add(tmdbChangeSettlingWindow))
		dayStr := day.Format("2006-01-02")
		dayConsistent := true
		perType := [2][]string{}
		for i, typ := range []string{"movie", "tv"} {
			res, err := s.readChangeDay(ctx, key, typ, dayStr, allowSkew)
			if err != nil {
				return checkpoint, err
			}
			perType[i] = res.ids
			if !res.consistent {
				dayConsistent = false
				slog.Warn("TMDB change pagination shifted; retaining checkpoint until pages stabilize",
					"service", "tmdb", "operation", "changes", "media_type", typ, "day", dayStr, "live_day", liveDay,
					"first_total_pages", res.firstPages, "min_total_pages", res.minPages, "max_total_pages", res.maxPages)
			}
		}
		if !dayConsistent {
			canAdvance = false
		}
		closed := !liveDay && canAdvance
		for i, typ := range []string{"movie", "tv"} {
			if err := s.queueMetadataIDs(ctx, typ, day, end, closed, perType[i]); err != nil {
				return checkpoint, err
			}
		}
		if !canAdvance {
			continue
		}
		nextCheckpoint := end
		if !liveDay {
			nextCheckpoint = day.AddDate(0, 0, 1)
		}
		if nextCheckpoint.Before(checkpoint) {
			nextCheckpoint = checkpoint
		}
		if err := s.DB.Metadata.Videos.AIOChangesThrough(ctx, nextCheckpoint); err != nil {
			return checkpoint, metadataStorageError(err)
		}
		checkpoint = nextCheckpoint
	}
	return checkpoint, nil
}
