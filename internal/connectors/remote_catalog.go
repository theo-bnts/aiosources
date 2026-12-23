package connectors

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

func validateRemoteCatalog(p model.Provider) error {
	for name := range p.HTTP.Headers {
		if strings.EqualFold(name, model.CatalogEntitiesHeader) || strings.EqualFold(name, model.CatalogDetailsHeader) || strings.EqualFold(name, model.CatalogAvailabilityServicesHeader) || strings.EqualFold(name, model.CatalogProtocolHeader) {
			return errors.New("catalog data permissions must use catalog_entities, not a custom header")
		}
	}
	u, err := url.Parse(p.URL)
	if err != nil || !validHTTPURL(u) || u.Scheme != "https" || len(p.URL) > 8192 || strings.TrimSpace(p.URL) != p.URL || u.RawQuery != "" || u.ForceQuery || strings.ContainsAny(u.Host, "\\%") {
		return errors.New("remote catalogue URL must be HTTPS without credentials, query parameters or fragments")
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && !outbound.AllowPeerIP(ip) {
		return errors.New("remote catalogue destination is not permitted")
	}
	if p.Auth.Type != "bearer" || !safeIdentifier.MatchString(p.Auth.SecretRef) {
		return errors.New("remote catalogue authentication requires a bearer secret_ref")
	}
	if p.HTTP.Method != http.MethodGet || p.HTTP.Body != nil || len(p.HTTP.Query) != 0 || len(p.HTTP.SecretHeaders) != 0 || len(p.Options) != 0 {
		return errors.New("remote catalogue requests require GET with no body, query overrides, additional credentials or adapter options")
	}
	if p.PageSize > 1000 {
		return errors.New("remote catalogue page_size must not exceed 1000")
	}
	if p.HTTP.ItemsPath != "/items" || p.Mapping.ID != "/id" || len(p.Mapping.Fields) != 0 || p.Pagination.Type != "cursor" || p.Pagination.In != "query" || p.Pagination.CursorParam != "cursor" || p.Pagination.SizeParam != "limit" || p.Pagination.NextPath != "/next_cursor" || p.Pagination.Start != 0 || p.Pagination.TotalPath != "" || p.Pagination.CurrentPath != "" {
		return errors.New("remote catalogue mode requires the fixed versioned catalogue envelope and cursor pagination")
	}
	return nil
}

// Private LAN and loopback HTTPS are intentional. DNS is checked again for every
// connection and only the validated IP is dialed, including through a selected
// proxy. Certificate verification still uses the original URL hostname.
func catalogDial(ctx context.Context, network, address string) (net.Conn, error) {
	dialer := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	return outbound.DialPeerWith(ctx, network, address, func(ctx context.Context, network, validated string) (net.Conn, error) {
		return outbound.Dial(ctx, network, validated, dialer.DialContext)
	})
}

func catalogText(value string) bool {
	return value != "" && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

func catalogFields(fields map[string]any) bool {
	for name, value := range fields {
		switch name {
		case "title", "size", "info_hash", "seeders", "leechers", "published_at", "category", "categories":
		default:
			return false
		}
		if values, ok := value.([]any); ok {
			for _, item := range values {
				if !model.CatalogScalar(item) {
					return false
				}
			}
		} else if !model.CatalogScalar(value) {
			return false
		}
	}
	return true
}

func catalogErrorMatches(response Response, err error, status int, code string) bool {
	if response.StatusCode != status || (err != nil && FailureCode(err) != "http") {
		return false
	}
	var body struct {
		Code string `json:"code"`
	}
	return decodeJSON(response.Body, &body) == nil && body.Code == code
}

func (c *httpJSONConnector) fetchCatalog(ctx context.Context, checkpoint json.RawMessage) (model.Page, error) {
	state := model.CatalogCursor{Version: 1}
	if len(checkpoint) != 0 {
		if err := decodeJSON(checkpoint, &state); err != nil || state.Version != 1 || (state.Mode != "" && state.Mode != "full" && state.Mode != "incremental") || (state.Cursor != "" && state.Checkpoint != "") || (state.Mode == "" && (state.Cursor != "" || state.InstanceID != "" || state.Done)) || (state.Mode != "" && state.InstanceID == "") || (state.Done && state.Checkpoint == "") {
			return model.Page{}, errors.New("invalid catalogue continuation state")
		}
	}
	if state.Done {
		return model.Page{Done: true, Next: checkpoint}, nil
	}
	query := url.Values{"limit": {strconv.Itoa(c.provider.PageSize)}}
	if state.Cursor != "" {
		query.Set("cursor", state.Cursor)
	} else if state.Checkpoint != "" {
		query.Set("checkpoint", state.Checkpoint)
	}
	headers := http.Header{"Accept": {"application/json"}, http.CanonicalHeaderKey(model.CatalogProtocolHeader): {strconv.Itoa(model.CatalogProtocol)}}
	if selection := c.provider.CatalogEntities.Header(); selection != "" {
		headers.Set(model.CatalogEntitiesHeader, selection)
	}
	if selection := c.provider.CatalogEntities.DetailsHeader(); selection != "" {
		headers.Set(model.CatalogDetailsHeader, selection)
	}
	if selection := c.provider.CatalogEntities.AvailabilityServicesHeader(); selection != "" {
		headers.Set(model.CatalogAvailabilityServicesHeader, selection)
	}
	response, err := c.client.Do(ctx, Request{Method: http.MethodGet, Query: query, DisableRedirects: true, Headers: headers})
	restarted := false
	// A peer that continually expires its cursors must not keep this attempt
	// downloading the first pages forever. A later Resume can try again.
	if !c.catalogRestarted && state.Cursor != "" && catalogErrorMatches(response, err, http.StatusGone, model.CatalogSnapshotExpiredCode) {
		// Expired snapshots cannot mix with their old staging. Request one new
		// authoritative Full and reset staging only after validating its page.
		// Keep the original endpoint/checkpoint fence and expected publisher.
		query.Del("cursor")
		response, err = c.client.Do(ctx, Request{Method: http.MethodGet, Query: query, DisableRedirects: true, Headers: headers})
		state.Mode, state.Cursor, state.Checkpoint = "", "", ""
		state.Protocol, state.Entities = 0, model.CatalogEntities{}
		state.Generation++
		restarted = true
	}
	page := model.Page{Body: response.Body, ContentType: "application/json", Next: checkpoint, RequireUniqueIDs: true, Metadata: map[string]any{"catalog_version": 1, "known_pages_managed": true}}
	if catalogErrorMatches(response, err, http.StatusUnprocessableEntity, model.CatalogSelectionMismatchCode) {
		return failPage(page, model.ErrInvalid, model.CatalogSelectionMismatchCode)
	}
	fail := func(message string) (model.Page, error) {
		page.Error = message
		page.Metadata["failure_code"] = "parse"
		return page, &FailureError{code: "parse"}
	}
	if err != nil {
		failure := safeFailure(err, "unknown")
		page.Error = failure.Error()
		page.Metadata["failure_code"] = FailureCode(failure)
		return page, failure
	}
	if response.StatusCode != http.StatusOK {
		failure := httpFailure(response.StatusCode)
		page.Error = failure.Error()
		page.Metadata["failure_code"] = FailureCode(failure)
		return page, failure
	}
	// Decode original item fragments separately so raw archives retain wire bytes,
	// including unsupported/malformed items, rather than re-marshaled copies.
	var envelope struct {
		Version    int                   `json:"version"`
		Entities   model.CatalogEntities `json:"entities"`
		Supplement json.RawMessage       `json:"supplement"`
		InstanceID string                `json:"instance_id"`
		Mode       string                `json:"mode"`
		Items      []json.RawMessage     `json:"items"`
		NextCursor string                `json:"next_cursor"`
		Checkpoint string                `json:"checkpoint"`
	}
	if !utf8.Valid(response.Body) || decodeJSON(response.Body, &envelope) != nil {
		return fail("invalid remote catalogue envelope")
	}
	expected := c.provider.CatalogEntities.Normalize()
	if envelope.Version >= 2 && envelope.Version <= model.CatalogProtocol {
		if expected.Empty() || !envelope.Entities.Valid() || !envelope.Entities.Intersect(expected).Equal(envelope.Entities) {
			return fail("Remote catalog returned unrequested data permissions")
		}
		if (envelope.Version == 2 || envelope.Version == 3) && envelope.Entities.UsesV4() {
			return failPage(page, model.ErrInvalid, "catalog_protocol_unsupported")
		}
		if !envelope.Entities.IncludesTorrents() && len(envelope.Items) > 0 {
			return fail("Remote catalog returned unrequested torrent records")
		}
		if len(envelope.Supplement) > 0 {
			decoder := json.NewDecoder(bytes.NewReader(envelope.Supplement))
			decoder.UseNumber()
			decoder.DisallowUnknownFields()
			if decoder.Decode(&page.CatalogSupplement) != nil || decoder.Decode(new(any)) != io.EOF {
				return fail("Invalid shared catalog data")
			}
		}
		now := time.Now()
		page.CatalogSupplement.LimitDates(now)
		if (envelope.Version == 2 && (envelope.Entities.HasTorrentDetails() || len(page.CatalogSupplement.Torrents) > 0)) || len(envelope.Items)+len(page.CatalogSupplement.Metadata)+len(page.CatalogSupplement.Availability)+len(page.CatalogSupplement.Torrents) > c.provider.PageSize || !page.CatalogSupplement.Valid(envelope.Entities, envelope.Version, now) {
			return fail("Invalid shared catalog data")
		}
	} else if envelope.Version == 1 && !expected.IncludesTorrents() {
		return failPage(page, model.ErrInvalid, "catalog_torrents_required")
	} else if !envelope.Entities.Empty() || len(envelope.Supplement) > 0 {
		return failPage(page, model.ErrInvalid, "catalog_protocol_unsupported")
	}
	if state.Protocol != 0 && (state.Protocol != envelope.Version || !state.Entities.Equal(envelope.Entities)) {
		return failPage(page, model.ErrInvalid, "catalog_permissions_changed")
	}
	// Match the loop protection used for ordinary torrent items. Validation still
	// runs first, so a self-origin marker cannot conceal a malformed payload.
	torrents := page.CatalogSupplement.Torrents[:0]
	for _, entry := range page.CatalogSupplement.Torrents {
		if entry.Origin.InstanceID != c.localInstanceID {
			torrents = append(torrents, entry)
		}
	}
	page.CatalogSupplement.Torrents = torrents
	page.Metadata["catalog_version"] = envelope.Version
	page.Metadata["shared_metadata"] = len(page.CatalogSupplement.Metadata)
	page.Metadata["shared_cache_observations"] = len(page.CatalogSupplement.Availability)
	page.Metadata["shared_torrent_information"] = len(page.CatalogSupplement.Torrents)
	if len(envelope.Items) == 0 {
		page.Metadata["auxiliary_response"] = true
	}
	page.Items = make([]model.Record, 0, len(envelope.Items))
	invalidItem := false
	for _, raw := range envelope.Items {
		record := model.Record{Raw: raw, ContentType: "application/json"}
		var item model.CatalogItem
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || decodeJSON(raw, &item) != nil || !catalogText(item.Origin.InstanceID) || !catalogText(item.Origin.ProviderID) || !catalogText(item.Origin.SourceID) || !model.MatchesCatalogItemID(item.ID, item.Origin) || !catalogFields(item.Fields) || !model.ValidCatalogDetails(item.Details, envelope.Entities, envelope.Version) || (len(item.Details) > 0 && envelope.Version < 3) || (item.Deleted && (envelope.Mode != "incremental" || len(item.Fields) != 0 || len(item.Details) > 0)) {
			record.Error = "invalid remote catalogue identity or fields"
			invalidItem = true
		} else {
			record.SourceID, record.Fields, record.Deleted = item.ID, item.Fields, item.Deleted
			if len(item.Details) > 0 {
				record.Fields = model.ReplaceCatalogDetails(item.Fields, item.Details)
			}
			record.Origin = &item.Origin
			record.Ignored = item.Origin.InstanceID == c.localInstanceID
		}
		page.Items = append(page.Items, record)
	}
	if envelope.Version > model.CatalogProtocol {
		return failPage(page, model.ErrInvalid, "catalog_protocol_unsupported")
	}
	if envelope.Version < 1 || !catalogText(envelope.InstanceID) || (envelope.Mode != "full" && envelope.Mode != "incremental") || envelope.Items == nil || len(envelope.Items) > c.provider.PageSize || (envelope.NextCursor == "") == (envelope.Checkpoint == "") || (envelope.NextCursor != "" && len(envelope.Items) == 0 && envelope.Version == 1) || len(envelope.NextCursor) > 16384 || len(envelope.Checkpoint) > 16384 {
		return fail("unsupported or inconsistent remote catalogue envelope")
	}
	if (state.InstanceID != "" && envelope.InstanceID != state.InstanceID) || (state.Mode != "" && envelope.Mode != state.Mode) || (state.Mode == "" && state.Checkpoint == "" && envelope.Mode != "full") || (envelope.NextCursor != "" && envelope.NextCursor == state.Cursor) {
		return fail("remote catalogue traversal changed identity or scope")
	}
	if invalidItem {
		return fail("remote catalogue contains invalid records")
	}
	page.Done = envelope.Checkpoint != ""
	page.ResetStaging = state.Mode == "" && envelope.Mode == "full"
	if restarted {
		c.catalogRestarted = true
		page.Metadata["catalog_snapshot_restarted"] = true
	}
	// A replacement snapshot can legitimately start with the same IDs. Keep
	// repeat detection active across every page and Resume in this generation.
	if state.Generation > 0 {
		page.Metadata["fingerprint_scope"] = "catalog:" + strconv.FormatUint(state.Generation, 10)
	}
	state.Protocol, state.Entities = envelope.Version, envelope.Entities.Normalize()
	state.InstanceID, state.Mode = envelope.InstanceID, envelope.Mode
	state.Cursor, state.Checkpoint, state.Done = envelope.NextCursor, envelope.Checkpoint, page.Done
	page.Next, err = json.Marshal(state)
	if err != nil {
		return fail("could not encode catalogue continuation")
	}
	return page, nil
}
