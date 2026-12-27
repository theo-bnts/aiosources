package debrid

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

// DLInventory reads every page before anything is added. A partial inventory
// cannot establish ownership: an add could return an item on a later page.
func (p *Client) DLInventory(ctx context.Context, key string) (map[string]bool, error) {
	prior := map[string]bool{}
	for page := 0; ; page++ {
		var items []dlTorrent
		if err := p.providerJSON(ctx, "debridlink", key, http.MethodGet, "seedbox/list?perPage=100&page="+strconv.Itoa(page), nil, &items); err != nil {
			return nil, err
		}
		if items == nil || len(items) > 100 || len(prior)+len(items) > 100000 {
			return nil, outbound.ErrInvalidResponse
		}
		for _, item := range items {
			if !ObjectID.MatchString(item.ID) || prior[item.ID] {
				return nil, outbound.ErrInvalidResponse
			}
			prior[item.ID] = true
		}
		if len(items) < 100 {
			return prior, nil
		}
	}
}

// DLCheck adds a bare hash, which the official API accepts only when it is
// already cached: unlike a magnet, this cannot start a transfer or send trackers.
// The item is then removed unless kept recognizes it as part of the account.
func (p *Client) DLCheck(ctx context.Context, key, hash string, kept func(id string) bool) (observed []model.AIOAvailability, checkErr error) {
	if err := ValidCheckHashes([]string{hash}); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	upload, stop := WithUploadGrace(ctx)
	item, err := p.dlAdd(upload, key, hash, hash)
	stop()
	id := item.ID
	confirmed := strings.EqualFold(item.Hash, hash)
	defer func() {
		if !ObjectID.MatchString(id) || kept(id) || !confirmed {
			return
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		var removed []string
		cleanupErr := p.providerJSON(cleanup, "debridlink", key, http.MethodDelete, "seedbox/"+url.PathEscape(id)+"/remove", nil, &removed)
		if cleanupErr == nil && !slices.Contains(removed, id) {
			cleanupErr = outbound.ErrInvalidResponse
		}
		if cleanupErr != nil && FailureCode(cleanupErr) != "not_found" && checkErr == nil {
			checkErr = &CleanupError{Cause: cleanupErr}
		}
	}()
	if err != nil {
		if dlBareHashUncached(err) {
			return []model.AIOAvailability{{Hash: hash, Cached: false, CheckedAt: time.Now(), Shareable: true}}, nil
		}
		return nil, ItemFailure(err)
	}
	if item.Zip || item.Hash == "" {
		item, err = p.dlInfo(ctx, key, id, hash)
		confirmed = confirmed || strings.EqualFold(item.Hash, hash)
	}
	if err != nil {
		return nil, ItemFailure(err)
	}
	if item.Percent == nil {
		return nil, nil
	}
	files, cached, ok := dlInspectReady(item)
	if !ok {
		return nil, ItemFailure(outbound.ErrInvalidResponse)
	}
	return []model.AIOAvailability{{Hash: hash, Cached: cached, CheckedAt: time.Now(), Files: files, Shareable: true}}, nil
}
