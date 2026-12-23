package torznab

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// ManagedParameter reports whether the client sets this search parameter itself,
// so that neither a source nor Query.Params may override it.
func ManagedParameter(name string) bool {
	switch strings.ToLower(name) {
	case "t", "apikey", "q", "cat", "offset", "limit", "extended", "o":
		return true
	}
	return false
}

func (c *Client) searchParameters(query Query) (url.Values, error) {
	if query.Offset < 0 || query.Limit < 0 {
		return nil, errors.New("torznab: offset and limit must be nonnegative")
	}
	mode := query.Mode
	if mode == "" {
		mode = ModeSearch
	}
	switch mode {
	case ModeSearch, ModeTV, ModeMovie, ModeMusic, ModeBook:
	default:
		return nil, ErrUnsupportedSearch
	}
	capability, advertised := c.caps.Searches[mode]
	if (advertised && !capability.Available) || (!advertised && mode != ModeSearch) {
		return nil, ErrUnsupportedSearch
	}
	params := make(url.Values, len(query.Params)+7)
	for name, values := range query.Params {
		if ManagedParameter(name) {
			return nil, errors.New("torznab: Params cannot override a reserved query parameter")
		}
		params[name] = append([]string(nil), values...)
	}
	limit := query.Limit
	if limit == 0 {
		limit = c.config.PageSize
	}
	if limit == 0 {
		limit = c.caps.Limits.Default
	}
	if limit == 0 {
		limit = c.caps.Limits.Max
	}
	if limit == 0 {
		limit = 100
	}
	if max := c.caps.Limits.Max; max > 0 && limit > max {
		limit = max
	}
	params.Set("t", string(mode))
	params.Set("offset", strconv.Itoa(query.Offset))
	params.Set("limit", strconv.Itoa(limit))
	params.Set("extended", "1")
	params.Set("o", "xml")
	if query.Text != "" {
		params.Set("q", query.Text)
	}
	if len(query.Categories) > 0 {
		categories := make([]string, 0, len(query.Categories))
		seen := make(map[int]struct{}, len(query.Categories))
		for _, id := range query.Categories {
			if id < 0 {
				return nil, errors.New("torznab: category IDs must be nonnegative")
			}
			if _, duplicate := seen[id]; !duplicate {
				categories = append(categories, strconv.Itoa(id))
				seen[id] = struct{}{}
			}
		}
		params.Set("cat", strings.Join(categories, ","))
	}
	return params, nil
}

// PageFingerprint detects repeated pages independently of item order and mutable
// counters. It falls back to descriptive fields when GUIDs, links and hashes are
// absent; the digest is pagination evidence, never a release's native identity.
func PageFingerprint(items []Item) [sha256.Size]byte {
	type identity struct {
		kind byte
		key  string
	}
	identities := make([]identity, len(items))
	for i, item := range items {
		switch {
		case item.GUID != "":
			identities[i] = identity{'g', item.GUID}
		case item.Link != "" && !isMagnet(item.Link):
			identities[i] = identity{'l', item.Link}
		case item.InfoHash != "":
			identities[i] = identity{'h', item.InfoHash}
		case item.Link != "":
			identities[i] = identity{'l', item.Link}
		default:
			key := item.Title
			if item.Size != nil {
				key += "\x00" + strconv.FormatInt(*item.Size, 10)
			}
			if item.PublishedAt != nil {
				key += "\x00" + item.PublishedAt.UTC().Format("2006-01-02T15:04:05.999999999Z")
			}
			identities[i] = identity{'t', key}
		}
	}
	sort.Slice(identities, func(i, j int) bool {
		if identities[i].kind != identities[j].kind {
			return identities[i].kind < identities[j].kind
		}
		return identities[i].key < identities[j].key
	})
	hash := sha256.New()
	var prefix [9]byte
	for _, item := range identities {
		prefix[0] = item.kind
		binary.LittleEndian.PutUint64(prefix[1:], uint64(len(item.key)))
		hash.Write(prefix[:])
		hash.Write([]byte(item.key))
	}
	var digest [sha256.Size]byte
	hash.Sum(digest[:0])
	return digest
}
