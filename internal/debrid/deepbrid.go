package debrid

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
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

// known is the file list read earlier for this torrent, in the order of its links.
func (p *Client) dbPrepare(ctx context.Context, key, magnet string, r release.Resource, cachedOnly bool, id string, known []model.AIOFile, saveID func(string) error) (result Playback, playErr error) {
	stage := "add"
	defer func() {
		if playErr != nil {
			playErr = playbackFailure(stage, playErr)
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
	item, err := p.dbInfo(ctx, key, id)
	if err != nil {
		return result, err
	}
	if !r.AllFiles && len(item.Links) > 1 && len(known) == len(item.Links) {
		stage = "file_selection"
		link, err := p.dbKnownLink(ctx, key, item, known, r)
		if err != nil || link != "" {
			result.URL, result.Files = link, known
			return result, err
		}
	}
	stage = "file_list"
	files, err := p.dbFiles(ctx, key, item, r)
	if err != nil {
		return result, err
	}
	stage = "file_selection"
	return dbSelect(files, r)
}

func dbSelect(files []model.AIOFile, r release.Resource) (Playback, error) {
	if !r.AllFiles && (r.Type == "movie" || r.Episode == nil) {
		candidates, unknown := 0, false
		for _, file := range files {
			if release.IsVideoFile(file.Path) {
				candidates++
				unknown = unknown || file.Size == 0
			}
		}
		if candidates > 1 && unknown {
			return Playback{}, FileSelectionError(files, r)
		}
	}
	return selectDirectPlayback(files, r)
}

// dbKnownLink requests only the link of the chosen file, because each request
// counts against the account. The answer is empty when the links changed order
// and every name must be read again.
func (p *Client) dbKnownLink(ctx context.Context, key string, item deepbridTorrent, known []model.AIOFile, r release.Resource) (string, error) {
	files := make([]model.AIOFile, len(known))
	for i, file := range known {
		files[i] = model.AIOFile{Path: file.Path, Size: file.Size, Link: item.Links[i]}
	}
	chosen, err := dbSelect(files, r)
	if err != nil {
		return "", err
	}
	generated, err := p.dbGenerate(ctx, key, chosen.URL)
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(files, func(file model.AIOFile) bool { return file.Link == chosen.URL && file.Path == generated.Path }) {
		return "", nil
	}
	return generated.Link, nil
}

func (p *Client) dbInfo(ctx context.Context, key, id string) (deepbridTorrent, error) {
	var item deepbridTorrent
	if !validPositiveProviderID(id) {
		return item, model.ErrInvalid
	}
	if err := p.providerJSON(ctx, "deepbrid", key, http.MethodGet, "torrents/info?id="+url.QueryEscape(id), nil, &item); err != nil {
		return item, err
	}
	if item.ID.String() != id {
		return item, NewError("not_found", "")
	}
	switch item.Status {
	case "downloaded":
	case "queued", "magnet_conversion", "waiting_files_selection", "downloading", "compressing", "uploading":
		return item, ErrPending
	case "error", "dead":
		return item, NewError("transfer_failed", "")
	case "magnet_error", "virus":
		return item, NewError("invalid_torrent", "")
	default:
		return item, outbound.ErrInvalidResponse
	}
	if len(item.Links) == 0 || len(item.Links) > 100 {
		return item, outbound.ErrInvalidResponse
	}
	for i, raw := range item.Links {
		link, err := HTTPSLink(raw)
		if err != nil {
			return item, err
		}
		item.Links[i] = link
	}
	return item, nil
}

// DBFiles confirms that a torrent is still ready. Its files never change, so
// their names are only requested when known does not list them all.
func (p *Client) DBFiles(ctx context.Context, key, id string, known []model.AIOFile) ([]model.AIOFile, error) {
	item, err := p.dbInfo(ctx, key, id)
	if err != nil {
		return nil, ItemFailure(err)
	}
	if len(known) == len(item.Links) {
		return known, nil
	}
	files, err := p.dbFiles(ctx, key, item, release.Resource{Type: "book"})
	return files, ItemFailure(err)
}

func (p *Client) dbFiles(ctx context.Context, key string, item deepbridTorrent, r release.Resource) ([]model.AIOFile, error) {
	if len(item.Links) == 1 {
		// One supported named file can use the documented account download link.
		file := []model.AIOFile{{Path: item.Filename, Link: item.Links[0]}}
		_, video := release.SelectFile(file, release.Resource{Type: "movie"})
		if video || r.Type == "book" && len(release.BookFiles(file)) == 1 || IsMultiFileResource(r.Type) && r.Type != "book" && len(release.DownloadFiles(file, r)) == 1 {
			return file, nil
		}
	}
	// Multi-file results must supply real file names before selection. Never
	// guess from an opaque short link or serve a ZIP as an episode.
	files := []model.AIOFile{}
	for _, link := range item.Links {
		file, err := p.dbGenerate(ctx, key, link)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	if !validProviderFiles(files) {
		return nil, outbound.ErrInvalidResponse
	}
	return files, nil
}

func (p *Client) dbGenerate(ctx context.Context, key, link string) (model.AIOFile, error) {
	var generated struct {
		Filename string          `json:"filename"`
		Size     json.RawMessage `json:"size"`
		Link     string          `json:"link"`
	}
	if err := p.providerJSON(ctx, "deepbrid", key, http.MethodPost, "generate/link", url.Values{"link": {link}}, &generated); err != nil {
		return model.AIOFile{}, err
	}
	link, err := HTTPSLink(generated.Link)
	if err != nil || generated.Filename == "" {
		return model.AIOFile{}, outbound.ErrInvalidResponse
	}
	var sizeText string
	if json.Unmarshal(generated.Size, &sizeText) != nil {
		sizeText = string(generated.Size)
	}
	size, _ := model.ParseByteSize(sizeText)
	return model.AIOFile{Path: generated.Filename, Link: link, Size: size}, nil
}

func validPositiveProviderID(id string) bool {
	if !ObjectID.MatchString(id) || len(id) > 19 {
		return false
	}
	value, err := json.Number(id).Int64()
	return err == nil && value > 0 && strconv.FormatInt(value, 10) == id
}
