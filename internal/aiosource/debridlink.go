package aiosource

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

type dlTorrent struct {
	ID      string   `json:"id"`
	Hash    string   `json:"hashString"`
	Zip     bool     `json:"isZip"`
	Percent *float64 `json:"downloadPercent"`
	Files   []struct {
		Name    string   `json:"name"`
		Size    *int64   `json:"size"`
		URL     string   `json:"downloadUrl"`
		Percent *float64 `json:"downloadPercent"`
	} `json:"files"`
}

func (p *ProviderHTTP) dlInfo(ctx context.Context, key, id, hash string) (dlTorrent, error) {
	var out []dlTorrent
	if !providerObjectID.MatchString(id) {
		return dlTorrent{}, model.ErrInvalid
	}
	if err := p.providerJSON(ctx, "debridlink", key, http.MethodGet, "seedbox/list?ids="+url.QueryEscape(id), nil, &out); err != nil {
		return dlTorrent{}, err
	}
	for _, item := range out {
		if item.ID == id {
			if item.Hash == "" {
				return item, ErrPending
			}
			if strings.EqualFold(item.Hash, hash) {
				return item, nil
			}
		}
	}
	return dlTorrent{}, newProviderError("not_found", "")
}

func dlParseFiles(item dlTorrent) (all, ready []model.AIOFile, err error) {
	if item.Zip || item.Files == nil || len(item.Files) > 10000 {
		return nil, nil, ErrInvalidResponse
	}
	all = make([]model.AIOFile, 0, len(item.Files))
	ready = make([]model.AIOFile, 0, len(item.Files))
	for _, file := range item.Files {
		if file.Name == "" || file.Size == nil || *file.Size < 0 || file.Percent == nil || *file.Percent < 0 || *file.Percent > 100 {
			return nil, nil, ErrInvalidResponse
		}
		if *file.Percent == 100 {
			if _, err := HTTPSLink(file.URL); err != nil {
				return nil, nil, err
			}
		}
		parsed := model.AIOFile{Path: file.Name, Size: *file.Size, Link: file.URL}
		all = append(all, parsed)
		if *file.Percent == 100 {
			ready = append(ready, parsed)
		}
	}
	if !validProviderFiles(all) {
		return nil, nil, ErrInvalidResponse
	}
	return all, ready, nil
}

// dlInspectReady reports whether a Debrid-Link torrent item has a complete,
// fully downloadable file set suitable for a cached availability observation.
func dlInspectReady(item dlTorrent) (files []model.AIOFile, cached, ok bool) {
	if item.Percent == nil {
		return nil, false, false
	}
	if *item.Percent != 100 {
		return nil, false, true
	}
	all, ready, err := dlParseFiles(item)
	if err != nil || len(ready) != len(all) || len(ready) == 0 {
		return nil, false, false
	}
	return ready, true, true
}

func (p *ProviderHTTP) dlAdd(ctx context.Context, key, hash, source string) (dlTorrent, error) {
	var item dlTorrent
	if err := p.providerJSON(ctx, "debridlink", key, http.MethodPost, "seedbox/add", url.Values{"url": {source}, "structureType": {"list"}}, &item); err != nil {
		return item, err
	}
	if !providerObjectID.MatchString(item.ID) || (item.Hash != "" && !strings.EqualFold(item.Hash, hash)) {
		return item, ErrInvalidResponse
	}
	return item, nil
}

// dlBareHashUncached reports whether Debrid-Link rejected a bare-hash
// seedbox/add probe with HTTP 422 because the torrent is not cached (rather
// than an authentication, rate-limit, subscription, account-limit or server error).
func dlBareHashUncached(err error) bool {
	var failure *ProviderError
	if !errors.As(err, &failure) || failure.HTTPCode != http.StatusUnprocessableEntity {
		return false
	}
	return failure.Code == "provider_error" || failure.Code == "invalid_torrent" || failure.Code == "not_cached"
}

// The official API accepts a bare hash only if it is already cached. Unlike
// submitting a magnet, this cannot start a new uncached transfer or send trackers.
func (p *ProviderHTTP) DLCheck(ctx context.Context, key string, hashes []string) ([]model.AIOAvailability, error) {
	if err := validCheckHashes(hashes); err != nil {
		return nil, err
	}
	out := []model.AIOAvailability{}
	for _, hash := range hashes {
		item, err := p.dlAdd(ctx, key, hash, hash)
		if err != nil {
			if dlBareHashUncached(err) {
				out = append(out, model.AIOAvailability{Hash: hash, Cached: false, CheckedAt: time.Now(), Shareable: true})
				continue
			}
			// Generic add failures do not prove a negative cache observation.
			if stopProviderChecks(err) {
				return out, err
			}
			continue
		}
		if item.Zip || item.Hash == "" {
			item, err = p.dlInfo(ctx, key, item.ID, hash)
		}
		if err != nil {
			if stopProviderChecks(err) {
				return out, err
			}
			continue
		}
		files, cached, ok := dlInspectReady(item)
		if !ok {
			continue
		}
		out = append(out, model.AIOAvailability{Hash: hash, Cached: cached, CheckedAt: time.Now(), Files: files, Shareable: true})
	}
	return out, nil
}

func (p *ProviderHTTP) dlPrepare(ctx context.Context, key, hash, magnet string, r Resource, cachedOnly bool, id string, saveID func(string) error) (result preparedPlayback, playErr error) {
	stage := "add"
	defer func() {
		if playErr != nil {
			playErr = &playbackError{stage: stage, cause: playErr}
		}
	}()
	var item dlTorrent
	var err error
	if id == "" {
		source := magnet
		if cachedOnly {
			source = hash
		}
		item, err = p.dlAdd(ctx, key, hash, source)
		if err != nil {
			if cachedOnly && dlBareHashUncached(err) {
				return result, newProviderError("not_cached", "")
			}
			return result, err
		}
		id = item.ID
		if err := saveID(id); err != nil {
			return result, err
		}
	} else {
		stage = "file_list"
		item, err = p.dlInfo(ctx, key, id, hash)
		if err != nil {
			return result, err
		}
	}
	if item.Zip || item.Hash == "" {
		item, err = p.dlInfo(ctx, key, id, hash)
		if err != nil {
			return result, err
		}
	}
	if item.Percent == nil || *item.Percent != 100 || item.Files == nil || len(item.Files) == 0 {
		return result, ErrPending
	}
	stage = "file_selection"
	all, ready, err := dlParseFiles(item)
	if err != nil {
		return result, err
	}
	if r.AllFiles && isMultiFileResourceType(r.Type) {
		if len(resourceDownloadFiles(all, r)) == 0 {
			return result, newProviderError("not_found", "")
		}
		if len(ready) != len(all) {
			return result, ErrPending
		}
		entries, total, err := selectArchiveEntries(ready, r, false)
		if err != nil {
			return result, err
		}
		if len(entries) > 1 {
			result.ArchiveEntries, result.ArchiveSize, result.Files = entries, total, ready
			return result, nil
		}
		if entries[0].Link == "" {
			return result, ErrInvalidResponse
		}
		result.URL, result.Files = entries[0].Link, ready
		return result, nil
	}
	selected, ok := SelectFile(all, r)
	if !ok {
		return result, fileSelectionError(all, r)
	}
	if len(ready) != len(all) {
		return result, ErrPending
	}
	for _, file := range ready {
		if file.Path == selected.Path && file.Size == selected.Size {
			result.URL, result.Files = file.Link, ready
			return result, nil
		}
	}
	return result, ErrPending
}
