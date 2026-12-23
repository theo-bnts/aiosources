package debrid

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/release"
)

var ObjectID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

type rdTorrent struct {
	ID     string `json:"id"`
	Hash   string `json:"hash"`
	Status string `json:"status"`
	Files  []struct {
		ID       int64  `json:"id"`
		Path     string `json:"path"`
		Bytes    int64  `json:"bytes"`
		Selected int    `json:"selected"`
	} `json:"files"`
	Links []string `json:"links"`
}

func (p *Client) rdInfo(ctx context.Context, key, id, hash string) (rdTorrent, error) {
	var item rdTorrent
	if !ObjectID.MatchString(id) || !model.ValidInfoHash(hash) {
		return item, model.ErrInvalid
	}
	if err := p.providerJSON(ctx, "realdebrid", key, http.MethodGet, "torrents/info/"+id, nil, &item); err != nil {
		return item, err
	}
	if item.ID != id || !strings.EqualFold(item.Hash, hash) {
		return item, NewError("not_found", "")
	}
	if item.Status == "" {
		return item, outbound.ErrInvalidResponse
	}
	return item, nil
}

func rdFiles(item rdTorrent, selectedOnly bool) ([]model.AIOFile, error) {
	if item.Files == nil {
		return nil, outbound.ErrInvalidResponse
	}
	files, selected, seen := []model.AIOFile{}, 0, map[int64]bool{}
	for _, raw := range item.Files {
		if raw.ID < 1 || raw.Path == "" || raw.Bytes < 0 || seen[raw.ID] || (raw.Selected != 0 && raw.Selected != 1) {
			return nil, outbound.ErrInvalidResponse
		}
		seen[raw.ID] = true
		if selectedOnly && raw.Selected == 0 {
			continue
		}
		file := model.AIOFile{ID: raw.ID, Path: strings.TrimPrefix(raw.Path, "/"), Size: raw.Bytes}
		if raw.Selected == 1 {
			if selected < len(item.Links) {
				file.Link = item.Links[selected]
			}
			selected++
		}
		files = append(files, file)
	}
	if selectedOnly && selected > 1 && len(item.Links) == 1 {
		return nil, NewError("packed_archive", "")
	}
	if selectedOnly && (selected != len(item.Links) || selected == 0) {
		return nil, outbound.ErrInvalidResponse
	}
	if !validProviderFiles(files) {
		return nil, outbound.ErrInvalidResponse
	}
	return files, nil
}

func (p *Client) rdWalkInventory(ctx context.Context, key string, visit func(rdTorrent) (stop bool, err error)) error {
	for page := 1; page <= 20; page++ {
		var items []rdTorrent
		if err := p.providerJSON(ctx, "realdebrid", key, http.MethodGet, "torrents?limit=5000&page="+strconv.Itoa(page), nil, &items); err != nil {
			return err
		}
		if items == nil {
			return outbound.ErrInvalidResponse
		}
		for _, item := range items {
			stop, err := visit(item)
			if err != nil {
				return err
			}
			if stop {
				return nil
			}
		}
		if len(items) < 5000 {
			return nil
		}
	}
	return nil
}

// The documented API no longer exposes global instant availability. Reading
// the caller's ready inventory is useful evidence, but a miss stays unknown and
// these account-specific observations never enter the shared cache.
func (p *Client) RDCheck(ctx context.Context, key string, hashes []string) ([]model.AIOAvailability, error) {
	if err := ValidCheckHashes(hashes); err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	for _, hash := range hashes {
		wanted[hash] = true
	}
	out := []model.AIOAvailability{}
	if len(wanted) == 0 {
		return out, nil
	}
	var itemErr error
	err := p.rdWalkInventory(ctx, key, func(item rdTorrent) (bool, error) {
		hash := strings.ToLower(item.Hash)
		if !wanted[hash] || item.Status != "downloaded" {
			return false, nil
		}
		info, err := p.rdInfo(ctx, key, item.ID, hash)
		if err != nil {
			if ctx.Err() != nil || StopChecks(err) {
				return false, err
			}
			itemErr = err
			return false, nil
		}
		if info.Status != "downloaded" {
			return false, nil
		}
		files, err := rdFiles(info, true)
		if err != nil {
			itemErr = err
			return false, nil
		}
		observed := model.AIOAvailability{Hash: hash, Cached: true, CheckedAt: time.Now(), Files: files}
		EmitAvailability(ctx, observed)
		out = append(out, observed)
		delete(wanted, hash)
		return len(wanted) == 0, nil
	})
	if err != nil {
		if ctx.Err() != nil && (len(out) > 0 || errors.Is(ctx.Err(), context.Canceled)) {
			return out, ctx.Err()
		}
		return out, err
	}
	if len(out) == 0 && itemErr != nil {
		return out, itemErr
	}
	return out, nil
}

func (p *Client) RDUnlock(ctx context.Context, key, link string) (string, error) {
	if _, err := HTTPSLink(link); err != nil {
		return "", err
	}
	var unlocked struct {
		Download string `json:"download"`
	}
	if err := p.providerJSON(ctx, "realdebrid", key, http.MethodPost, "unrestrict/link", url.Values{"link": {link}}, &unlocked); err != nil {
		return "", err
	}
	return HTTPSLink(unlocked.Download)
}

func (p *Client) rdPrepare(ctx context.Context, key, hash, magnet string, r release.Resource, cachedOnly bool, id string, saveID func(string) error) (result Playback, playErr error) {
	stage := "inventory"
	defer func() {
		if playErr != nil {
			playErr = &PlaybackError{Stage: stage, Cause: playErr}
		}
	}()
	if id == "" && cachedOnly {
		// Never submit a torrent to test an unavailable global cache endpoint.
		if err := p.rdWalkInventory(ctx, key, func(item rdTorrent) (bool, error) {
			if strings.EqualFold(item.Hash, hash) && item.Status == "downloaded" {
				id = item.ID
				return true, nil
			}
			return false, nil
		}); err != nil {
			return result, err
		}
		if id == "" {
			return result, NewError("not_cached", "")
		}
	}
	if id == "" {
		stage = "add"
		var created struct {
			ID string `json:"id"`
		}
		if err := p.providerJSON(ctx, "realdebrid", key, http.MethodPost, "torrents/addMagnet", url.Values{"magnet": {magnet}}, &created); err != nil {
			return result, err
		}
		if !ObjectID.MatchString(created.ID) {
			return result, outbound.ErrInvalidResponse
		}
		id = created.ID
		if err := saveID(id); err != nil {
			return result, err
		}
	}
	stage = "file_list"
	item, err := p.rdInfo(ctx, key, id, hash)
	if err != nil {
		return result, err
	}
	if item.Status == "waiting_files_selection" {
		// A continuation is bound to an earlier explicit download request. It
		// can complete that selection, but never creates a replacement transfer.
		if cachedOnly {
			return result, ErrPending
		}
		files, err := rdFiles(item, false)
		if err != nil {
			return result, err
		}
		stage = "file_selection"
		if r.AllFiles && IsMultiFileResource(r.Type) {
			if len(release.DownloadFiles(files, r)) == 0 {
				return result, NewError("not_found", "")
			}
		} else if _, ok := release.SelectFile(files, r); !ok {
			return result, FileSelectionError(files, r)
		}
		stage = "add"
		if err := p.providerJSON(ctx, "realdebrid", key, http.MethodPost, "torrents/selectFiles/"+id, url.Values{"files": {"all"}}, nil); err != nil {
			return result, err
		}
		item, err = p.rdInfo(ctx, key, id, hash)
		if err != nil {
			return result, err
		}
	}
	switch item.Status {
	case "downloaded":
	case "error", "dead":
		return result, NewError("transfer_failed", "")
	case "magnet_error", "virus":
		return result, NewError("invalid_torrent", "")
	case "queued", "magnet_conversion", "waiting_files_selection", "downloading", "compressing", "uploading":
		return result, ErrPending
	default:
		return result, outbound.ErrInvalidResponse
	}
	files, err := rdFiles(item, true)
	if err != nil {
		return result, err
	}
	stage = "file_selection"
	if r.AllFiles && IsMultiFileResource(r.Type) {
		entries, total, err := SelectArchiveEntries(files, r, true)
		if err != nil {
			return result, err
		}
		if len(entries) > 1 {
			result.ArchiveEntries, result.ArchiveSize, result.Files = entries, total, files
			return result, nil
		}
		stage = "unlock"
		result.URL, err = p.RDUnlock(ctx, key, entries[0].Link)
		result.Files = files
		return result, err
	}
	file, err := selectProviderFile(files, r)
	if err != nil {
		return result, err
	}
	if _, err := HTTPSLink(file.Link); err != nil {
		return result, err
	}
	stage = "unlock"
	result.URL, err = p.RDUnlock(ctx, key, file.Link)
	result.Files = files
	return result, err
}

func ValidCheckHashes(hashes []string) error {
	if len(hashes) > 100 {
		return model.ErrInvalid
	}
	for _, hash := range hashes {
		if !model.ValidInfoHash(hash) {
			return model.ErrInvalid
		}
	}
	return nil
}
