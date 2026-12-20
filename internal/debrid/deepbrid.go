package debrid

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/release"
)

type deepbridTorrent struct {
	ID       json.Number `json:"id"`
	Filename string      `json:"filename"`
	Status   string      `json:"status"`
	Links    []string    `json:"links"`
}

func (p *Client) dbPrepare(ctx context.Context, key, hash, magnet string, r release.Resource, cachedOnly bool, id string, saveID func(string) error) (result Playback, playErr error) {
	stage := "add"
	defer func() {
		if playErr != nil {
			playErr = &PlaybackError{Stage: stage, Cause: playErr}
		}
	}()
	if id == "" {
		// No documented global cache check or cached-only add operation exists.
		// A source without authorization to download must never be submitted.
		if cachedOnly {
			return result, NewError("not_cached", "")
		}
		var created struct {
			ID        json.Number `json:"id"`
			TorrentID json.Number `json:"torrent_id"`
		}
		if err := p.providerJSON(ctx, "deepbrid", key, http.MethodPost, "torrents/add", url.Values{"magnet": {magnet}}, &created); err != nil {
			return result, err
		}
		id = created.ID.String()
		if id == "" {
			id = created.TorrentID.String()
		}
		if created.ID != "" && created.TorrentID != "" && created.ID != created.TorrentID {
			return result, outbound.ErrInvalidResponse
		}
		if !validPositiveProviderID(id) {
			return result, outbound.ErrInvalidResponse
		}
		if err := saveID(id); err != nil {
			return result, err
		}
	}
	if !validPositiveProviderID(id) {
		return result, model.ErrInvalid
	}
	stage = "file_list"
	files, err := p.DBFiles(ctx, key, id, r)
	if err != nil {
		return result, err
	}
	if !r.AllFiles && (r.Type == "movie" || r.Episode == nil) {
		candidates, unknown := 0, false
		for _, file := range files {
			if release.IsVideoFile(file.Path) {
				candidates++
				unknown = unknown || file.Size == 0
			}
		}
		if candidates > 1 && unknown {
			stage = "file_selection"
			return result, FileSelectionError(files, r)
		}
	}
	stage = "file_selection"
	if r.AllFiles && IsMultiFileResource(r.Type) {
		entries, total, err := SelectArchiveEntries(files, r, false)
		if err != nil {
			return result, err
		}
		if len(entries) > 1 {
			result.ArchiveEntries, result.ArchiveSize, result.Files = entries, total, files
			return result, nil
		}
		if entries[0].Link == "" {
			return result, outbound.ErrInvalidResponse
		}
		result.URL, result.Files = entries[0].Link, files
		return result, nil
	}
	file, ok := release.SelectFile(files, r)
	if !ok {
		return result, FileSelectionError(files, r)
	}
	result.URL, result.Files = file.Link, files
	return result, nil
}

func (p *Client) DBFiles(ctx context.Context, key, id string, resources ...release.Resource) ([]model.AIOFile, error) {
	if !validPositiveProviderID(id) {
		return nil, model.ErrInvalid
	}
	var item deepbridTorrent
	if err := p.providerJSON(ctx, "deepbrid", key, http.MethodGet, "torrents/info?id="+url.QueryEscape(id), nil, &item); err != nil {
		return nil, err
	}
	if item.ID.String() != id {
		return nil, NewError("not_found", "")
	}
	switch item.Status {
	case "downloaded":
	case "queued", "magnet_conversion", "waiting_files_selection", "downloading", "compressing", "uploading":
		return nil, ErrPending
	case "error", "dead", "magnet_error", "virus":
		return nil, NewError("invalid_torrent", "")
	default:
		return nil, outbound.ErrInvalidResponse
	}
	if len(item.Links) == 0 || len(item.Links) > 100 {
		return nil, outbound.ErrInvalidResponse
	}
	files := []model.AIOFile{}
	for _, raw := range item.Links {
		link, err := HTTPSLink(raw)
		if err != nil {
			return nil, err
		}
		if len(item.Links) == 1 {
			// One supported named file can use the documented account download link.
			file := model.AIOFile{Path: item.Filename, Link: link}
			booksAllowed := len(resources) == 0 || resources[0].Type == "book"
			directAllowed := len(resources) > 0 && (resources[0].Type == "torrent" || resources[0].Type == "game" || resources[0].Type == "software" || resources[0].Type == "music") && len(release.DownloadFiles([]model.AIOFile{file}, resources[0])) == 1
			if _, ok := release.SelectFile([]model.AIOFile{file}, release.Resource{Type: "movie"}); ok || booksAllowed && len(release.BookFiles([]model.AIOFile{file})) == 1 || directAllowed {
				files = append(files, file)
				continue
			}
		}
		// Multi-file results must supply real file names before selection. Never
		// guess from an opaque short link or serve a ZIP as an episode.
		var generated struct {
			Filename string          `json:"filename"`
			Size     json.RawMessage `json:"size"`
			Link     string          `json:"link"`
		}
		if err := p.providerJSON(ctx, "deepbrid", key, http.MethodPost, "generate/link", url.Values{"link": {link}}, &generated); err != nil {
			return nil, err
		}
		link, err = HTTPSLink(generated.Link)
		if err != nil || generated.Filename == "" {
			return nil, outbound.ErrInvalidResponse
		}
		var sizeText string
		if json.Unmarshal(generated.Size, &sizeText) != nil {
			sizeText = string(generated.Size)
		}
		size, _ := model.ParseByteSize(sizeText)
		files = append(files, model.AIOFile{Path: generated.Filename, Link: link, Size: size})
	}
	if !validProviderFiles(files) {
		return nil, outbound.ErrInvalidResponse
	}
	return files, nil
}

func validPositiveProviderID(id string) bool {
	if !ObjectID.MatchString(id) || len(id) > 19 {
		return false
	}
	value, err := json.Number(id).Int64()
	return err == nil && value > 0 && strconv.FormatInt(value, 10) == id
}
