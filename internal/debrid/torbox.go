package debrid

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/release"
)

type tbFile struct {
	ID   *int64 `json:"id"`
	Name string `json:"name"`
	Size *int64 `json:"size"`
}

func tbFiles(b json.RawMessage) ([]model.AIOFile, bool) {
	var raw []tbFile
	if json.Unmarshal(b, &raw) != nil || raw == nil {
		return nil, false
	}
	out := []model.AIOFile{}
	for _, f := range raw {
		if f.ID == nil || *f.ID < 0 || f.Size == nil {
			return nil, false
		}
		out = append(out, model.AIOFile{ID: *f.ID, Path: f.Name, Size: *f.Size})
	}
	return out, validProviderFiles(out)
}

func (p *Client) TBCheck(ctx context.Context, key string, hashes []string) ([]model.AIOAvailability, error) {
	if err := ValidCheckHashes(hashes); err != nil {
		return nil, err
	}
	if len(hashes) == 0 {
		return []model.AIOAvailability{}, nil
	}
	q := url.Values{"hash": {strings.Join(hashes, ",")}, "format": {"object"}, "list_files": {"true"}}
	raw, err := p.request(ctx, "torbox", key, "GET", "torrents/checkcached?"+q.Encode(), nil, "")
	if err != nil {
		return nil, err
	}
	var items map[string]json.RawMessage
	if json.Unmarshal(raw, &items) != nil || items == nil {
		return nil, outbound.ErrInvalidResponse
	}
	out := []model.AIOAvailability{}
	complete := true
	byHash := map[string]model.AIOAvailability{}
	for h, b := range items {
		var item struct {
			Hash, Name string
			Size       *int64
			Files      json.RawMessage
		}
		if json.Unmarshal(b, &item) != nil || !model.ValidInfoHash(h) || !strings.EqualFold(h, item.Hash) || item.Name == "" || item.Size == nil || *item.Size < 0 {
			complete = false
			continue
		}
		v := model.AIOAvailability{Hash: strings.ToLower(h), Cached: true, CheckedAt: time.Now()}
		v.Shareable = true
		if files, ok := tbFiles(item.Files); ok {
			v.Files = files
		}
		byHash[v.Hash] = v
	}
	for _, h := range hashes {
		h = strings.ToLower(h)
		if v, ok := byHash[h]; ok {
			out = append(out, v)
		} else if complete {
			out = append(out, model.AIOAvailability{Hash: h, Cached: false, CheckedAt: time.Now(), Shareable: true})
		}
	}
	return out, nil
}

// tbAbandoned reports a download TorBox gave up on. TorBox can name the failed
// step, as in "failed (processing)", and does not document every state, so any
// other one still counts as in progress.
func tbAbandoned(state string) bool {
	state = strings.ToLower(strings.TrimSpace(state))
	return strings.HasPrefix(state, "failed") || state == "error" || state == "dead" || state == "missingfiles"
}

func (p *Client) TBPlay(ctx context.Context, key, hash, magnet string, r release.Resource) (link string, playErr error) {
	link, _, _, playErr = p.TBPrepare(ctx, key, hash, magnet, r, false, "")
	return
}

// Preparation IDs stay in the administrator's open view. Readiness checks
// read that account item without recreating a deleted or unfinished download.
// Verify its hash again before selecting or unlocking any file.
func (p *Client) TBPrepare(ctx context.Context, key, hash, magnet string, r release.Resource, cachedOnly bool, preparationID string) (link, prepared string, archive Archive, playErr error) {
	stage := "add"
	resuming := preparationID != ""
	defer func() {
		if playErr != nil {
			playErr = &PlaybackError{Stage: stage, Cause: playErr}
		}
	}()
	var b json.RawMessage
	var err error
	if preparationID == "" {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		if cachedOnly {
			if err := form.WriteField("add_only_if_cached", "true"); err != nil {
				return "", prepared, archive, err
			}
		}
		// Large packs are zipped by default, which hides the files to play.
		if err := form.WriteField("allow_zip", "false"); err != nil {
			return "", prepared, archive, err
		}
		if err := form.WriteField("magnet", magnet); err != nil {
			return "", prepared, archive, err
		}
		if err := form.Close(); err != nil {
			return "", prepared, archive, err
		}
		b, err = p.request(ctx, "torbox", key, "POST", "torrents/createtorrent", &body, form.FormDataContentType())
		if err != nil {
			return "", prepared, archive, err
		}
		var created struct {
			ID       *int64 `json:"torrent_id"`
			QueuedID *int64 `json:"queued_id"`
			Hash     string `json:"hash"`
		}
		if json.Unmarshal(b, &created) != nil || !strings.EqualFold(created.Hash, hash) {
			return "", prepared, archive, outbound.ErrInvalidResponse
		}
		if created.ID == nil && created.QueuedID != nil {
			return "", prepared, archive, NewError("account_limit", "")
		}
		if created.ID == nil || *created.ID < 0 {
			return "", prepared, archive, outbound.ErrInvalidResponse
		}
		preparationID = strconv.FormatInt(*created.ID, 10)
	}
	prepared = preparationID
	q := url.Values{"bypass_cache": {"true"}, "id": {prepared}}
	stage = "file_list"
	b, err = p.request(ctx, "torbox", key, "GET", "torrents/mylist?"+q.Encode(), nil, "")
	if err != nil {
		return "", prepared, archive, err
	}
	var item struct {
		Hash     string
		State    string `json:"download_state"`
		Finished bool   `json:"download_finished"`
		Present  bool   `json:"download_present"`
		Files    json.RawMessage
	}
	if json.Unmarshal(b, &item) != nil {
		return "", prepared, archive, outbound.ErrInvalidResponse
	}
	if !strings.EqualFold(item.Hash, hash) {
		if resuming && item.Hash != "" {
			return "", prepared, archive, NewError("not_found", "")
		}
		return "", prepared, archive, outbound.ErrInvalidResponse
	}
	if !item.Finished || !item.Present {
		if tbAbandoned(item.State) {
			return "", prepared, archive, NewError("transfer_failed", "")
		}
		return "", prepared, archive, ErrPending
	}
	files, ok := tbFiles(item.Files)
	if !ok {
		return "", prepared, archive, outbound.ErrInvalidResponse
	}
	stage = "file_selection"
	if r.AllFiles && IsMultiFileResource(r.Type) {
		valid := release.DownloadFiles(files, r)
		if len(valid) == 0 {
			return "", prepared, archive, NewError("not_found", "")
		}
		if len(valid) > 1 {
			q = url.Values{"token": {key}, "torrent_id": {prepared}, "zip_link": {"true"}, "redirect": {"false"}}
			archive = Archive{Native: true, FileCount: len(valid), TotalSize: sumFileSizes(valid)}
		} else {
			q = url.Values{"token": {key}, "torrent_id": {prepared}, "file_id": {strconv.FormatInt(valid[0].ID, 10)}, "redirect": {"false"}}
		}
	} else {
		file, ok := release.SelectFile(files, r)
		if !ok {
			return "", prepared, archive, FileSelectionError(files, r)
		}
		q = url.Values{"token": {key}, "torrent_id": {prepared}, "file_id": {strconv.FormatInt(file.ID, 10)}, "redirect": {"false"}}
	}
	stage = "unlock"
	b, err = p.request(ctx, "torbox", key, "GET", "torrents/requestdl?"+q.Encode(), nil, "")
	if err != nil {
		return "", prepared, archive, err
	}
	if json.Unmarshal(b, &link) != nil {
		return "", prepared, archive, outbound.ErrInvalidResponse
	}
	link, err = HTTPSLink(link)
	return link, prepared, archive, err
}
