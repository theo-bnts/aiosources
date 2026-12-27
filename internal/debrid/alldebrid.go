package debrid

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

// Documented demonstration keys authenticate static fixtures, not an account.
// Check them locally too so previously issued public links fail closed.
func AllDebridDemoKey(key string) bool {
	switch key {
	case "staticDemoApikeyPrem", "staticDemoApikeyTria", "staticDemoApikeyFree":
		return true
	default:
		return false
	}
}

func (p *Client) ad(ctx context.Context, key, path string, form url.Values, out any, validate func() error) error {
	_, err := p.requestData(ctx, "alldebrid", key, "POST", path, strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", func(data json.RawMessage) error {
		if json.Unmarshal(data, out) != nil {
			return outbound.ErrInvalidResponse
		}
		return validate()
	})
	return err
}

const ADReadyStatus = 4
const adLastFailureStatus = 15

type ADMagnet struct {
	ID     int64           `json:"id"`
	Hash   string          `json:"hash"`
	Status *int            `json:"statusCode"`
	Ready  *bool           `json:"ready"`
	Error  json.RawMessage `json:"error"`
}

func validAD(m ADMagnet) bool {
	return m.ID > 0 && model.ValidInfoHash(m.Hash) && (len(m.Error) == 0 || string(m.Error) == "null")
}

func (p *Client) ADInventory(ctx context.Context, key string) ([]ADMagnet, error) {
	var out struct {
		Magnets []ADMagnet `json:"magnets"`
	}
	err := p.ad(ctx, key, "v4.1/magnet/status", url.Values{}, &out, func() error {
		if out.Magnets == nil {
			return outbound.ErrInvalidResponse
		}
		for _, m := range out.Magnets {
			if !validAD(m) || m.Status == nil || *m.Status < 0 || *m.Status > adLastFailureStatus {
				return outbound.ErrInvalidResponse
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out.Magnets, nil
}

func (p *Client) ADAdd(ctx context.Context, key, hash, magnet string) (ADMagnet, error) {
	var out struct {
		Magnets []ADMagnet `json:"magnets"`
	}
	var m ADMagnet
	err := p.ad(ctx, key, "v4/magnet/upload", url.Values{"magnets[]": {magnet}}, &out, func() error {
		if len(out.Magnets) != 1 || !validAD(out.Magnets[0]) || !strings.EqualFold(out.Magnets[0].Hash, hash) {
			return outbound.ErrInvalidResponse
		}
		// Keep the verified ID on failure so callers can clean up only a
		// transfer they actually created.
		m = out.Magnets[0]
		if m.Ready == nil {
			return outbound.ErrInvalidResponse
		}
		return nil
	})
	return m, ItemFailure(err)
}

func ExistingAD(items []ADMagnet, hash string) *ADMagnet {
	var found *ADMagnet
	for i := range items {
		m := &items[i]
		if strings.EqualFold(m.Hash, hash) {
			if found == nil || *m.Status == ADReadyStatus || (*found.Status > ADReadyStatus && *m.Status < ADReadyStatus) {
				found = m
			}
		}
	}
	return found
}

type adNode struct {
	Name     string          `json:"n"`
	Size     *int64          `json:"s"`
	Link     *string         `json:"l"`
	Children json.RawMessage `json:"e"`
}

func flattenAD(raw json.RawMessage, parent string, depth int) ([]model.AIOFile, error) {
	if depth > 32 {
		return nil, outbound.ErrInvalidResponse
	}
	var nodes []adNode
	// AllDebrid garbles the tree of a torrent holding a folder named "files" and
	// sends objects as sizes. Rebuilding it could deliver an incomplete archive.
	if json.Unmarshal(raw, &nodes) != nil || nodes == nil {
		return nil, outbound.ErrInvalidResponse
	}
	out := []model.AIOFile{}
	for _, n := range nodes {
		if n.Name == "" {
			return nil, outbound.ErrInvalidResponse
		}
		path := n.Name
		if parent != "" {
			path = parent + "/" + path
		}
		if len(n.Children) > 0 {
			children, err := flattenAD(n.Children, path, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, children...)
		} else {
			if n.Size == nil || n.Link == nil {
				return nil, outbound.ErrInvalidResponse
			}
			out = append(out, model.AIOFile{Path: path, Size: *n.Size, Link: *n.Link})
		}
	}
	return out, nil
}

func (p *Client) ADFiles(ctx context.Context, key string, id int64) ([]model.AIOFile, error) {
	var out struct {
		Magnets []struct {
			// The file endpoint returns quoted IDs in its documented examples;
			// status/upload use numbers. Preserve exact integer identity for both.
			ID    json.Number     `json:"id"`
			Files json.RawMessage `json:"files"`
			Error json.RawMessage `json:"error"`
		} `json:"magnets"`
	}
	var files []model.AIOFile
	err := p.ad(ctx, key, "v4/magnet/files", url.Values{"id[]": {strconv.FormatInt(id, 10)}}, &out, func() error {
		for _, m := range out.Magnets {
			if m.ID.String() == strconv.FormatInt(id, 10) && (len(m.Error) == 0 || string(m.Error) == "null") {
				var err error
				files, err = flattenAD(m.Files, "", 0)
				if err == nil && !validProviderFiles(files) {
					err = outbound.ErrInvalidResponse
				}
				return err
			}
		}
		return outbound.ErrInvalidResponse
	})
	return files, ItemFailure(err)
}

func (p *Client) ADDelete(ctx context.Context, key string, id int64) error {
	var out struct {
		Message string `json:"message"`
	}
	return p.ad(ctx, key, "v4/magnet/delete", url.Values{"id": {strconv.FormatInt(id, 10)}}, &out, func() error {
		if out.Message == "" {
			return outbound.ErrInvalidResponse
		}
		return nil
	})
}

func (p *Client) ADUnlock(ctx context.Context, key, link string) (string, error) {
	var out struct {
		Link string `json:"link"`
	}
	var unlocked string
	err := p.ad(ctx, key, "v4/link/unlock", url.Values{"link": {link}}, &out, func() error {
		var err error
		unlocked, err = HTTPSLink(out.Link)
		return err
	})
	return unlocked, ItemFailure(err)
}
