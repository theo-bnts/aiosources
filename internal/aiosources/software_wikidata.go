package aiosources

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/software"
	"github.com/theo-bnts/aiosources/internal/store"
)

const (
	softwareWikidataMaxAge    = 24 * time.Hour
	softwareWikidataBatchSize = 50 // Wikimedia limit of titles or items per request
	softwareWikimediaRate     = 3  // Wikimedia limit: 200 requests per minute
)

func (s *softwareSync) syncSoftwareWikidataIcons(ctx context.Context, h *operationHistory, state model.SoftwareStatus, gen int64, markImporting func() error) (bool, error) {
	// Wikidata has no conditional requests and computes the whole list each time.
	if state.WikidataIconsSyncedAt != nil && time.Since(*state.WikidataIconsSyncedAt) < softwareWikidataMaxAge {
		return false, nil
	}
	if err := s.DB.Metadata.Software.SetSoftwarePhase(ctx, "wikidata_icons"); err != nil {
		return false, err
	}
	h.checkpoint(ctx, "software_wikidata_icons")
	items, err := fetchWikimedia(ctx, s, h, "Wikidata icon index", s.softwareWikidataQueryEndpoint(),
		url.Values{"query": {software.WikidataIconQuery}, "format": {"json"}}, software.ParseWikidataIconItems)
	if err != nil {
		return false, err
	}
	existing, err := s.DB.Metadata.Software.LoadSoftwareIconHashes(ctx, software.IconProviderWikidata)
	if err != nil {
		return false, err
	}
	unchanged := make([]string, 0, len(items))
	toRead := make([]software.WikidataIconItem, 0, len(items))
	for _, item := range items {
		if id := strings.ToLower(item.ID); existing[id].SourceHash == item.Hash {
			unchanged = append(unchanged, id)
		} else {
			toRead = append(toRead, item)
		}
	}
	if err = s.DB.Metadata.Software.TouchSoftwareIcons(ctx, software.IconProviderWikidata, gen, unchanged); err != nil {
		return false, err
	}

	updated := false
	lastHistory := time.Now()
	for len(toRead) > 0 {
		files := []string{}
		count := 0
		for _, item := range toRead {
			if count > 0 && len(files)+len(item.Files) > softwareWikidataBatchSize {
				break
			}
			files = append(files, item.Files[:min(len(item.Files), softwareWikidataBatchSize)]...)
			count++
		}
		icons, err := s.readWikidataIcons(ctx, h, toRead[:count], files)
		if err != nil {
			return false, err
		}
		toRead = toRead[count:]
		for _, icon := range icons {
			if icon.IconRef != "" || existing[icon.ExternalID].IconRef != "" {
				updated = true
			}
		}
		if updated {
			if err = markImporting(); err != nil {
				return false, err
			}
		}
		if err = s.DB.Metadata.Software.SaveSoftwareIconBatch(ctx, software.IconProviderWikidata, gen, icons, int64(len(icons)), 0); err != nil {
			return false, err
		}
		h.run.Processed += int64(len(icons))
		if time.Since(lastHistory) >= 5*time.Second {
			h.checkpoint(ctx, "software_wikidata_icons")
			lastHistory = time.Now()
		}
	}

	prunedWithIcon, err := s.DB.Metadata.Software.PruneSoftwareProviderIcons(ctx, software.IconProviderWikidata, gen)
	if err != nil {
		return false, err
	}
	if prunedWithIcon > 0 {
		updated = true
		if err = markImporting(); err != nil {
			return false, err
		}
	}
	now := time.Now().UTC()
	return updated, s.DB.Metadata.Software.SaveSoftwareCursors(ctx, store.SoftwareCursors{WikidataIconsSyncedAt: &now})
}

// readWikidataIcons keeps the first usable image of each item. Items without one
// are stored too, so that they are not read again until their images change.
func (s *softwareSync) readWikidataIcons(ctx context.Context, h *operationHistory, items []software.WikidataIconItem, files []string) ([]software.IconEntry, error) {
	refs, err := fetchWikimedia(ctx, s, h, "Wikimedia Commons", s.softwareCommonsEndpoint(), software.CommonsImageQuery(files), software.ParseCommonsImages)
	if err != nil {
		return nil, err
	}
	icons := make([]software.IconEntry, len(items))
	named := []string{}
	for i, item := range items {
		icons[i] = software.IconEntry{Provider: software.IconProviderWikidata, ExternalID: strings.ToLower(item.ID), SourceHash: item.Hash}
		for _, file := range item.Files {
			if refs[file] != "" {
				icons[i].IconRef = refs[file]
				named = append(named, item.ID)
				break
			}
		}
	}
	if len(named) == 0 {
		return icons, nil
	}
	names, err := fetchWikimedia(ctx, s, h, "Wikidata", s.softwareWikidataEndpoint(), software.WikidataNamesQuery(named), software.ParseWikidataNames)
	if err != nil {
		return nil, err
	}
	for i, item := range items {
		if known, ok := names[item.ID]; ok {
			icons[i].Name, icons[i].Aliases = known.Name, known.Aliases
		} else {
			icons[i].IconRef = ""
		}
	}
	return icons, nil
}

func fetchWikimedia[T any](ctx context.Context, s *softwareSync, h *operationHistory, label, endpoint string, query url.Values, parse func(io.Reader) (T, error)) (T, error) {
	var none T
	request := s.softwareRequest("software_wikidata_icons", label, endpoint+"?"+query.Encode())
	request.wait, request.archive = s.wikimediaRate.wait, true
	res, err := s.openCatalog(ctx, h, request)
	if err != nil {
		return none, err
	}
	defer res.close()
	if res.StatusCode != http.StatusOK {
		return none, res.rejected()
	}
	// The services also announce their failures with a success status.
	answer, err := parse(res.body)
	if err != nil {
		return none, res.readFailure(ctx)
	}
	return answer, nil
}
