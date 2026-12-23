// Package debrid implements provider requests, availability checks and playback preparation.
package debrid

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/theo-bnts/aiosources/internal/outbound"
)

var ErrPending = errors.New("torrent is not ready")

type Client struct {
	Timeout                        func(context.Context) (time.Duration, error)
	Client                         *http.Client
	ADBase, TBBase                 string
	RDBase, PMBase, DLBase, DBBase string
	mu                             sync.Mutex
	next                           map[string]time.Time
}

func New() *Client {
	return &Client{
		Client: &http.Client{Timeout: 60 * time.Second, CheckRedirect: outbound.NoRedirect},
		ADBase: "https://api.alldebrid.com",
		TBBase: "https://api.torbox.app/v1/api",
		RDBase: "https://api.real-debrid.com/rest/1.0",
		PMBase: "https://www.premiumize.me/api",
		DLBase: "https://debrid-link.com/api/v2",
		DBBase: "https://www.deepbrid.com/api/v1",
		next:   map[string]time.Time{},
	}
}

func (p *Client) pace(ctx context.Context, service string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	gap := 250 * time.Millisecond
	if service == "alldebrid" {
		gap = 110 * time.Millisecond
	} else if service == "torbox" {
		gap = 200 * time.Millisecond
	}
	now := time.Now()
	at := p.next[service]
	if now.After(at) {
		at = now
	}
	p.next[service] = at.Add(gap)
	p.mu.Unlock()
	return outbound.Wait(ctx, time.Until(at))
}

// uploadGrace stays well within the time allowed for shutdown.
const uploadGrace = 10 * time.Second

// WithUploadGrace keeps an upload running briefly after its caller leaves. The
// service adds the item as soon as it receives the request, and only its answer
// identifies the temporary item to remove.
func WithUploadGrace(ctx context.Context) (context.Context, context.CancelFunc) {
	upload, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() {
		select {
		case <-upload.Done():
		case <-time.After(uploadGrace):
			cancel()
		}
	})
	return upload, func() { stop(); cancel() }
}

func (p *Client) request(ctx context.Context, service, key, method, path string, body io.Reader, contentType string) (json.RawMessage, error) {
	return p.requestData(ctx, service, key, method, path, body, contentType, nil)
}

func (p *Client) requestData(ctx context.Context, service, key, method, path string, body io.Reader, contentType string, validate func(json.RawMessage) error) (payload json.RawMessage, requestErr error) {
	started, meta := time.Now(), providerResponseMetadata{}
	defer func() { recordProviderCall(ctx, strings.Split(path, "?")[0], meta.Status, started, requestErr) }()
	b, err := p.exchange(ctx, service, key, method, path, body, contentType, &meta)
	if err != nil {
		return nil, err
	}
	defer clear(b)
	var envelope struct {
		Status  string          `json:"status"`
		Success *bool           `json:"success"`
		Demo    json.RawMessage `json:"demo"`
		Data    json.RawMessage `json:"data"`
		Error   json.RawMessage `json:"error"`
	}
	if json.Unmarshal(b, &envelope) != nil {
		return nil, outbound.ErrInvalidResponse
	}
	if service == "alldebrid" && len(envelope.Demo) > 0 {
		switch string(envelope.Demo) {
		case `true`, `"true"`:
			return nil, NewError("authentication", "")
		case `false`, `"false"`, `null`:
		default:
			return nil, outbound.ErrInvalidResponse
		}
	}
	success := envelope.Success != nil && *envelope.Success
	if service == "alldebrid" {
		success = envelope.Status == "success"
	}
	if !success {
		return nil, NewError("provider_error", "")
	}
	if service == "alldebrid" {
		var data struct {
			Error   json.RawMessage `json:"error"`
			Magnets []struct {
				Error json.RawMessage `json:"error"`
			} `json:"magnets"`
		}
		if json.Unmarshal(envelope.Data, &data) == nil {
			if len(data.Error) > 0 && string(data.Error) != "null" {
				return nil, NewError(providerResponseError(data.Error).Code, meta.RetryAfter)
			}
			for _, magnet := range data.Magnets {
				if len(magnet.Error) > 0 && string(magnet.Error) != "null" {
					return nil, NewError(providerResponseError(magnet.Error).Code, meta.RetryAfter)
				}
			}
		}
	}
	if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
		return nil, outbound.ErrInvalidResponse
	}
	if validate != nil {
		if err := validate(envelope.Data); err != nil {
			return nil, err
		}
	}
	return envelope.Data, nil
}

func HTTPSLink(s string) (string, error) {
	if len(s) > 8192 || strings.ContainsAny(s, "\r\n\x00") {
		return "", outbound.ErrInvalidResponse
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Hostname() == "" || u.User != nil || u.Opaque != "" || strings.ContainsAny(u.Host, "\\%") {
		return "", outbound.ErrInvalidResponse
	}
	return u.String(), nil
}
